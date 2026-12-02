package body Core.Ckpt_Order with SPARK_Mode is
   ----------------------------------------------------------------------------------------------------------------
   --  The instructions.

   function Tmp_Ins (K : Instr_Kind) return Instr
   is (Instr'(Kind => K, Role => R_Ckp_Temp, others => <>));

   function Term (K : Instr_Kind) return Instr
   is (Instr'(Kind => K, others => <>));

   function Point_Ins (P : Point_Kind; Ignore : Boolean) return Instr
   is (Instr'(Kind => K_Point, Point => P, Ignore => Ignore, others => <>));

   --  The body is streamed by Go in as many writes as it needs: Off and Size stay 0.
   function Body_Ins return Instr
   is (Instr'(Tmp_Ins (K_Write) with delta What => W_Ckp_Body));

   function Header_Ins return Instr
   is (Instr'(Tmp_Ins (K_Write) with delta What => W_Ckp_Header, Size => Ckp_Header_Len));

   function Cleanup_Close return Instr
   is (Instr'(Tmp_Ins (K_Close) with delta Ignore => True));

   function Cleanup_Remove return Instr
   is (Instr'(Tmp_Ins (K_Remove) with delta Ignore => True));

   ----------------------------------------------------------------------------------------------------------------
   --  What the steps share.

   procedure End_Op (C : in out Ckpt_Context; K : Instr_Kind; Ins : out Instr)
   with
     Pre  => not C.Open,
     Post => C = (C'Old with delta Phase => Ph_K_Idle) and then Ins = Term (K);

   procedure End_Op (C : in out Ckpt_Context; K : Instr_Kind; Ins : out Instr) is
   begin
      C.Phase := Ph_K_Idle;
      Ins := Term (K);
   end End_Op;

   --  The file is open and fails the checkpoint: it is closed, whatever the outcome, and then removed unless the writer
   --  has stopped, and the checkpoint fails (Stop is False), or it ends with the stop of the writer (Stop is True).
   procedure Begin_Cleanup (C : in out Ckpt_Context; Stop : Boolean; Ins : out Instr)
   with
     Pre  =>
       C.Created
       and then C.Open
       and then not C.Renamed
       and then not C.Dir_Synced
       and then (if Stop then C.Stopped),
     Post =>
       C = (C'Old with delta Phase => Ph_K_Cl_Close, Clean_Remove => not Stop, Clean_Stop => Stop)
       and then Ins = Cleanup_Close;

   procedure Begin_Cleanup (C : in out Ckpt_Context; Stop : Boolean; Ins : out Instr) is
   begin
      C.Phase := Ph_K_Cl_Close;
      C.Clean_Remove := not Stop;
      C.Clean_Stop := Stop;
      Ins := Cleanup_Close;
   end Begin_Cleanup;

   --  An instruction on the file has failed, and the file is closed: it is removed unless the writer has stopped, and
   --  the checkpoint fails.
   procedure Fail_Closed (C : in out Ckpt_Context; Ins : out Instr)
   with
     Pre  =>
       C.Created
       and then not C.Open
       and then not C.Renamed
       and then not C.Dir_Synced
       and then not C.Clean_Remove
       and then not C.Clean_Stop,
     Post =>
       (if C'Old.Stopped
        then C = (C'Old with delta Phase => Ph_K_Idle) and then Ins = Term (K_Fail)
        else C = (C'Old with delta Phase => Ph_K_Cl_Remove, Clean_Remove => True) and then Ins = Cleanup_Remove);

   procedure Fail_Closed (C : in out Ckpt_Context; Ins : out Instr) is
   begin
      if C.Stopped then
         End_Op (C, K_Fail, Ins);
      else
         C.Phase := Ph_K_Cl_Remove;
         C.Clean_Remove := True;
         Ins := Cleanup_Remove;
      end if;
   end Fail_Closed;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps.

   procedure Step_K_Create (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Create and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Create, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Create (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         C.Created := True;
         C.Open := True;
         if C.Stopped then
            Begin_Cleanup (C, True, Ins);
         else
            C.Phase := Ph_K_Body;
            Ins := Body_Ins;
         end if;
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_K_Create;

   procedure Step_K_Body (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Body and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Body, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Body (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         if C.Stopped then
            Begin_Cleanup (C, True, Ins);
         else
            C.Phase := Ph_K_Header;
            Ins := Header_Ins;
         end if;
      else
         Begin_Cleanup (C, False, Ins);
      end if;
   end Step_K_Body;

   procedure Step_K_Header (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Header and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Header, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Header (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         if C.Stopped then
            Begin_Cleanup (C, True, Ins);
         else
            C.Phase := Ph_K_Sync;
            Ins := Tmp_Ins (K_Sync);
         end if;
      else
         Begin_Cleanup (C, False, Ins);
      end if;
   end Step_K_Header;

   procedure Step_K_Sync (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Sync and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Sync, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Sync (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         C.Tmp_Synced := True;
         C.Phase := Ph_K_Close;
         Ins := Tmp_Ins (K_Close);
      else
         C.Sync_Failed := True;
         Begin_Cleanup (C, False, Ins);
      end if;
   end Step_K_Sync;

   procedure Step_K_Close (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Close and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Close, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Close (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      C.Open := False;
      if O = O_Ok then
         C.Phase := Ph_K_Point_Synced;
         Ins := Point_Ins (P_Ckp_Synced, False);
      else
         Fail_Closed (C, Ins);
      end if;
   end Step_K_Close;

   procedure Step_K_Point_Synced (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Point_Synced and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Point_Synced, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Point_Synced (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         if C.Stopped then
            End_Op (C, K_Stop, Ins);
         else
            C.Phase := Ph_K_Rename;
            Ins := Tmp_Ins (K_Rename);
         end if;
      else
         Fail_Closed (C, Ins);
      end if;
   end Step_K_Point_Synced;

   procedure Step_K_Rename (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Rename and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Rename, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Rename (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         C.Renamed := True;
         C.Phase := Ph_K_Point_Renamed;
         Ins := Point_Ins (P_Ckp_Renamed, True);
      else
         Fail_Closed (C, Ins);
      end if;
   end Step_K_Rename;

   procedure Step_K_Point_Renamed (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Point_Renamed and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Point_Renamed, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Point_Renamed (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Stopped := C.Stopped or else S;
      if C.Stopped then
         End_Op (C, K_Stop, Ins);
      else
         C.Phase := Ph_K_Sync_Dir;
         Ins := Instr'(Kind => K_Sync_Dir, Role => R_Root, others => <>);
      end if;
   end Step_K_Point_Renamed;

   procedure Step_K_Sync_Dir (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Sync_Dir and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Sync_Dir, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Sync_Dir (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      C.Stopped := C.Stopped or else S;
      if O = O_Ok then
         C.Dir_Synced := True;
         C.Phase := Ph_K_Mark;
         Ins := Term (K_Mark);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_K_Sync_Dir;

   procedure Step_K_Mark (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Mark and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Mark, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Mark (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Stopped := C.Stopped or else S;
      C.Phase := Ph_K_Point_Done;
      Ins := Point_Ins (P_Ckp_Done, True);
   end Step_K_Mark;

   procedure Step_K_Point_Done (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Point_Done and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Point_Done, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Point_Done (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Stopped := C.Stopped or else S;
      End_Op (C, K_Done, Ins);
   end Step_K_Point_Done;

   procedure Step_K_Cl_Close (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Cl_Close and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Cl_Close, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Cl_Close (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Stopped := C.Stopped or else S;
      C.Open := False;
      if C.Clean_Stop then
         End_Op (C, K_Stop, Ins);
      elsif C.Stopped then
         End_Op (C, K_Fail, Ins);
      else
         C.Phase := Ph_K_Cl_Remove;
         Ins := Cleanup_Remove;
      end if;
   end Step_K_Cl_Close;

   procedure Step_K_Cl_Remove (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_K_Cl_Remove and then Valid_Ckpt (C) and then Outcome_Ok (Ph_K_Cl_Remove, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);

   procedure Step_K_Cl_Remove (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Stopped := C.Stopped or else S;
      End_Op (C, K_Fail, Ins);
   end Step_K_Cl_Remove;

   ----------------------------------------------------------------------------------------------------------------
   --  The entries.

   procedure Begin_Ckpt (C : out Ckpt_Context; S : Boolean; Ins : out Instr) is
   begin
      C := Null_Ckpt;
      C.Stopped := S;
      if S then
         Ins := Term (K_Stop);
      else
         C.Phase := Ph_K_Create;
         Ins := Tmp_Ins (K_Create);
      end if;
   end Begin_Ckpt;

   procedure Next_Ckpt (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr) is
   begin
      case C.Phase is
         when Ph_K_Idle =>
            Ins := Term (K_None);   --  not reached: the precondition

         when Ph_K_Create =>
            Step_K_Create (C, O, S, Ins);

         when Ph_K_Body =>
            Step_K_Body (C, O, S, Ins);

         when Ph_K_Header =>
            Step_K_Header (C, O, S, Ins);

         when Ph_K_Sync =>
            Step_K_Sync (C, O, S, Ins);

         when Ph_K_Close =>
            Step_K_Close (C, O, S, Ins);

         when Ph_K_Point_Synced =>
            Step_K_Point_Synced (C, O, S, Ins);

         when Ph_K_Rename =>
            Step_K_Rename (C, O, S, Ins);

         when Ph_K_Point_Renamed =>
            Step_K_Point_Renamed (C, O, S, Ins);

         when Ph_K_Sync_Dir =>
            Step_K_Sync_Dir (C, O, S, Ins);

         when Ph_K_Mark =>
            Step_K_Mark (C, O, S, Ins);

         when Ph_K_Point_Done =>
            Step_K_Point_Done (C, O, S, Ins);

         when Ph_K_Cl_Close =>
            Step_K_Cl_Close (C, O, S, Ins);

         when Ph_K_Cl_Remove =>
            Step_K_Cl_Remove (C, O, S, Ins);
      end case;
   end Next_Ckpt;
end Core.Ckpt_Order;
