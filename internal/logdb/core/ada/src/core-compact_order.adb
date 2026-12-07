package body Core.Compact_Order with SPARK_Mode is
   use type Failures.I64;

   ----------------------------------------------------------------------------------------------------------------
   --  What the steps share.

   --  The compaction ends: Fail, or Stop if a stopping instruction failed.
   procedure End_Err (C : in out Compact_Context; Ins : out Instr)
   with
     Pre  => Base_Ok (C) and then C.Failed,
     Post =>
       C = (C'Old with delta Phase => Ph_Idle) and then Ins = Term (if C'Old.Stopped then K_Stop else K_Fail);

   procedure End_Err (C : in out Compact_Context; Ins : out Instr) is
   begin
      C.Phase := Ph_Idle;
      Ins := Term (if C.Stopped then K_Stop else K_Fail);
   end End_Err;

   procedure End_Done (C : in out Compact_Context; Ins : out Instr)
   with Post => C = (C'Old with delta Phase => Ph_Idle) and then Ins = Term (K_Done);

   procedure End_Done (C : in out Compact_Context; Ins : out Instr) is
   begin
      C.Phase := Ph_Idle;
      Ins := Term (K_Done);
   end End_Done;

   --  The segments of the new generation that have their header stay open: they are closed, whatever the outcome,
   --  before the compaction ends (Fail, or Stop if a stopping instruction failed).
   procedure Begin_Abandon (C : in out Compact_Context; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C)
       and then C.Failed
       and then C.Work = R_None
       and then not C.Clean_Remove
       and then not C.Switched
       and then not C.Ckpt_Ok
       and then C.Old_N = 0
       and then C.Old_I = 0
       and then C.Ab_I = 0,
     Post =>
       (if C'Old.Seg_N = 0
        then
          C = (C'Old with delta Phase => Ph_Idle)
          and then Ins = Term (if C'Old.Stopped then K_Stop else K_Fail)
        else
          C = (C'Old with delta Phase => Ph_Ab_Close, Ab_I => 1)
          and then Ins = Instr'(Gen_Ins (C, K_Close, 1) with delta Ignore => True));

   procedure Begin_Abandon (C : in out Compact_Context; Ins : out Instr) is
   begin
      if C.Seg_N = 0 then
         End_Err (C, Ins);
      else
         C.Phase := Ph_Ab_Close;
         C.Ab_I := 1;
         Ins := Instr'(Gen_Ins (C, K_Close, 1) with delta Ignore => True);
      end if;
   end Begin_Abandon;

   --  The file under work is closed, and perhaps removed, and then the abandon follows.
   procedure Begin_Cleanup (C : in out Compact_Context; Remove : Boolean; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C)
       and then C.Failed
       and then Work_Ok (C)
       and then Remove /= C.Stopped
       and then not C.Clean_Remove
       and then not C.Switched
       and then not C.Ckpt_Ok
       and then not C.End_Written
       and then C.Old_N = 0
       and then C.Old_I = 0
       and then C.Ab_I = 0,
     Post =>
       C = (C'Old with delta Phase => Ph_Cl_Close, Clean_Remove => Remove) and then Ins = Work_Ins (C'Old, K_Close);

   procedure Begin_Cleanup (C : in out Compact_Context; Remove : Boolean; Ins : out Instr) is
   begin
      C.Phase := Ph_Cl_Close;
      C.Clean_Remove := Remove;
      Ins := Work_Ins (C, K_Close);
   end Begin_Cleanup;

   --  The file under work has been closed: it is removed, and then the abandon follows.
   procedure Begin_Remove (C : in out Compact_Context; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C)
       and then C.Failed
       and then not C.Stopped
       and then Work_Ok (C)
       and then not C.Clean_Remove
       and then not C.Switched
       and then not C.Ckpt_Ok
       and then not C.End_Written
       and then C.Old_N = 0
       and then C.Old_I = 0
       and then C.Ab_I = 0,
     Post => C = (C'Old with delta Phase => Ph_Cl_Remove) and then Ins = Work_Ins (C'Old, K_Remove);

   procedure Begin_Remove (C : in out Compact_Context; Ins : out Instr) is
   begin
      C.Phase := Ph_Cl_Remove;
      Ins := Work_Ins (C, K_Remove);
   end Begin_Remove;

   --  The first segment of the new generation is made, after the segments of other generations and the files of the
   --  objects.
   procedure Begin_Seg (C : in out Compact_Context; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C)
       and then Early (C)
       and then not C.Cfg.Replace
       and then C.Rm_I = C.Cfg.N_Other
       and then C.Dirs_Done = C.Dirs_Seen
       and then C.Work = R_None
       and then not C.Work_Synced
       and then not C.Clean_Remove,
     Post =>
       C = (C'Old with delta Phase => Ph_G_Create, Work => R_Gen_Seg) and then Ins = Gen_Ins (C'Old, K_Create, 1);

   procedure Begin_Seg (C : in out Compact_Context; Ins : out Instr) is
   begin
      C.Phase := Ph_G_Create;
      C.Work := R_Gen_Seg;
      Ins := Gen_Ins (C, K_Create, 1);
   end Begin_Seg;

   --  The frame is written in the last segment.
   procedure Emit_Frame (C : in out Compact_Context; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C)
       and then Running (C)
       and then C.Hdr_Durable
       and then C.Name_Durable
       and then C.Frame_Len >= 1
       and then C.Seg_End <= Max_Len - C.Frame_Len
       and then not C.End_Written,
     Post =>
       C = (C'Old with delta Phase => Ph_Fr_Write, Seg_Synced => False) and then Ins = Frame_Ins (C);

   procedure Emit_Frame (C : in out Compact_Context; Ins : out Instr) is
   begin
      C.Phase := Ph_Fr_Write;
      C.Seg_Synced := False;
      Ins := Frame_Ins (C);
   end Emit_Frame;

   --  The frame whose length is Frame_Len: it goes in the last segment, unless the limit says a new one, which is made
   --  after the sync of the last.
   procedure Place_Frame (C : in out Compact_Context; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C)
       and then Running (C)
       and then C.Hdr_Durable
       and then C.Name_Durable
       and then C.Frame_Len >= 1
       and then C.Seg_End <= Max_Len - C.Frame_Len
       and then C.Seg_N < Max_Seg_Index
       and then not C.End_Written,
     Post =>
       (C = (C'Old with delta Phase => Ph_Ro_Sync) and then Ins = Gen_Ins (C'Old, K_Sync, C'Old.Seg_N))
       or else
         (C = (C'Old with delta Phase => Ph_Fr_Write, Seg_Synced => False) and then Ins = Frame_Ins (C));

   procedure Place_Frame (C : in out Compact_Context; Ins : out Instr) is
   begin
      if C.Seg_End > Header_Len and then I64 (C.Seg_End + C.Frame_Len) > C.Cfg.Limit then
         C.Phase := Ph_Ro_Sync;
         Ins := Gen_Ins (C, K_Sync, C.Seg_N);
      else
         Emit_Frame (C, Ins);
      end if;
   end Place_Frame;

   ----------------------------------------------------------------------------------------------------------------
   --  The segments of other generations.

   procedure Step_Rm_Remove (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Rm_Remove and then Valid_Compact (C) and then Outcome_Ok (Ph_Rm_Remove, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Rm_Remove (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Rm_I := C.Rm_I + 1;
         C.Phase := Ph_Rm_Sync_Log;
         Ins := Plain (K_Sync_Dir, R_Log);
      else
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_Rm_Remove;

   procedure Step_Rm_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Rm_Sync_Log and then Valid_Compact (C) and then Outcome_Ok (Ph_Rm_Sync_Log, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Rm_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         if C.Rm_I < C.Cfg.N_Other then
            C.Phase := Ph_Rm_Remove;
            Ins := Idx_Ins (K_Remove, R_Other_Seg, C.Rm_I);
         elsif C.Cfg.Files then
            C.Phase := Ph_Wt_Object;
            Ins := Want_Ins (Want_Object);
         else
            Begin_Seg (C, Ins);
         end if;
      else
         C.Stopped := True;
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_Rm_Sync_Log;

   ----------------------------------------------------------------------------------------------------------------
   --  The files of the objects.

   procedure Offer_Object (C : in out Compact_Context; X : Offer_Item; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Wt_Object and then Valid_Compact (C) and then Offer_Ok (C, X),
     Post => Offer_Post (C'Old, C, X, Ins);

   procedure Offer_Object (C : in out Compact_Context; X : Offer_Item; Ins : out Instr) is
   begin
      case X.Kind is
         when Of_Object      =>
            if Integer (X.Dir) /= C.Last_Dir then
               C.Dirs_Seen := C.Dirs_Seen + 1;
               C.Last_Dir := Integer (X.Dir);
            end if;
            if X.Rewrite then
               C.Phase := Ph_Ob_Create;
               C.Work := R_Obj_Temp;
               Ins := Obj_Ins (K_Create, C.Obj_N);
            else
               Ins := Want_Ins (Want_Object);
            end if;

         when Of_Objects_End =>
            if C.Dirs_Seen > 0 then
               C.Phase := Ph_Wt_Dir;
               Ins := Want_Ins (Want_Dir);
            else
               Begin_Seg (C, Ins);
            end if;

         when Of_Abort       =>
            C.Failed := True;
            End_Err (C, Ins);

         when others         =>
            Ins := Term (K_None);   --  not reached: the precondition
      end case;
   end Offer_Object;

   procedure Step_Ob_Create (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ob_Create and then Valid_Compact (C) and then Outcome_Ok (Ph_Ob_Create, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ob_Create (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_Ob_Write;
         Ins := Instr'(Obj_Ins (K_Write, C.Obj_N) with delta What => W_Obj_Data);
      else
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_Ob_Create;

   procedure Step_Ob_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ob_Write and then Valid_Compact (C) and then Outcome_Ok (Ph_Ob_Write, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ob_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_Ob_Sync;
         Ins := Obj_Ins (K_Sync, C.Obj_N);
      else
         C.Failed := True;
         Begin_Cleanup (C, True, Ins);
      end if;
   end Step_Ob_Write;

   procedure Step_Ob_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ob_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_Ob_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ob_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Work_Synced := True;
         C.Phase := Ph_Ob_Close;
         Ins := Obj_Ins (K_Close, C.Obj_N);
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Cleanup (C, False, Ins);
      end if;
   end Step_Ob_Sync;

   procedure Step_Ob_Close (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ob_Close and then Valid_Compact (C) and then Outcome_Ok (Ph_Ob_Close, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ob_Close (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_Ob_Rename;
         Ins := Obj_Ins (K_Rename, C.Obj_N);
      else
         C.Failed := True;
         Begin_Remove (C, Ins);
      end if;
   end Step_Ob_Close;

   procedure Step_Ob_Rename (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ob_Rename and then Valid_Compact (C) and then Outcome_Ok (Ph_Ob_Rename, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ob_Rename (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Obj_N := C.Obj_N + 1;
         C.Work := R_None;
         C.Work_Synced := False;
         C.Phase := Ph_Wt_Object;
         Ins := Want_Ins (Want_Object);
      else
         C.Failed := True;
         Begin_Remove (C, Ins);
      end if;
   end Step_Ob_Rename;

   procedure Offer_Dir (C : in out Compact_Context; X : Offer_Item; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Wt_Dir and then Valid_Compact (C) and then Offer_Ok (C, X),
     Post => Offer_Post (C'Old, C, X, Ins);

   procedure Offer_Dir (C : in out Compact_Context; X : Offer_Item; Ins : out Instr) is
   begin
      C.Cur_Dir := X.Dir;
      C.Phase := Ph_Dr_Sync;
      Ins := Dir_Ins (X.Dir);
   end Offer_Dir;

   procedure Step_Dr_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Dr_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_Dr_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Dr_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Dirs_Done := C.Dirs_Done + 1;
         if C.Dirs_Done < C.Dirs_Seen then
            C.Phase := Ph_Wt_Dir;
            Ins := Want_Ins (Want_Dir);
         else
            Begin_Seg (C, Ins);
         end if;
      else
         C.Stopped := True;
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_Dr_Sync;

   ----------------------------------------------------------------------------------------------------------------
   --  A segment of the new generation.

   procedure Step_G_Create (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_G_Create and then Valid_Compact (C) and then Outcome_Ok (Ph_G_Create, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_G_Create (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_G_Write;
         Ins := Header_Ins (C, False);
      else
         C.Failed := True;
         C.Work := R_None;
         Begin_Abandon (C, Ins);
      end if;
   end Step_G_Create;

   procedure Step_G_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_G_Write and then Valid_Compact (C) and then Outcome_Ok (Ph_G_Write, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_G_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Seg_N := C.Seg_N + 1;
         C.Seg_End := Header_Len;
         C.Seg_Synced := False;
         C.Hdr_Durable := False;
         C.Name_Durable := False;
         C.Work := R_None;
         C.Phase := Ph_G_Sync;
         Ins := Gen_Ins (C, K_Sync, C.Seg_N);
      else
         C.Failed := True;
         Begin_Cleanup (C, True, Ins);
      end if;
   end Step_G_Write;

   procedure Step_G_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_G_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_G_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_G_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Hdr_Durable := True;
         C.Seg_Synced := True;
         C.Phase := Ph_G_Sync_Log;
         Ins := Plain (K_Sync_Dir, R_Log);
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Abandon (C, Ins);
      end if;
   end Step_G_Sync;

   procedure Step_G_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_G_Sync_Log and then Valid_Compact (C) and then Outcome_Ok (Ph_G_Sync_Log, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_G_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Name_Durable := True;
         if C.Frame_Len >= 1 then
            Emit_Frame (C, Ins);
         else
            C.Phase := Ph_Wt_Frame;
            Ins := Want_Ins (Want_Frame);
         end if;
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Abandon (C, Ins);
      end if;
   end Step_G_Sync_Log;

   ----------------------------------------------------------------------------------------------------------------
   --  The base.

   procedure Offer_Frame (C : in out Compact_Context; X : Offer_Item; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Wt_Frame and then Valid_Compact (C) and then Offer_Ok (C, X),
     Post => Offer_Post (C'Old, C, X, Ins);

   procedure Offer_Frame (C : in out Compact_Context; X : Offer_Item; Ins : out Instr) is
   begin
      case X.Kind is
         when Of_Frame     =>
            C.Frame_Len := X.Len;
            Place_Frame (C, Ins);

         when Of_Base_Done =>
            C.Phase := Ph_Bs_Sync;
            Ins := Gen_Ins (C, K_Sync, C.Seg_N);

         when Of_Abort     =>
            C.Failed := True;
            Begin_Abandon (C, Ins);

         when others       =>
            Ins := Term (K_None);   --  not reached: the precondition
      end case;
   end Offer_Frame;

   procedure Offer_End (C : in out Compact_Context; X : Offer_Item; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Wt_End and then Valid_Compact (C) and then Offer_Ok (C, X),
     Post => Offer_Post (C'Old, C, X, Ins);

   procedure Offer_End (C : in out Compact_Context; X : Offer_Item; Ins : out Instr) is
   begin
      C.Frame_Len := X.Len;
      C.Is_End := True;
      Place_Frame (C, Ins);
   end Offer_End;

   procedure Step_Ro_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ro_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_Ro_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ro_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Seg_Synced := True;
         C.Work := R_Gen_Seg;
         C.Work_Synced := False;
         C.Phase := Ph_G_Create;
         Ins := Gen_Ins (C, K_Create, C.Seg_N + 1);
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Abandon (C, Ins);
      end if;
   end Step_Ro_Sync;

   procedure Step_Fr_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Fr_Write and then Valid_Compact (C) and then Outcome_Ok (Ph_Fr_Write, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Fr_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Seg_End := C.Seg_End + C.Frame_Len;
         C.Frame_Len := 0;
         if C.Is_End then
            C.End_Written := True;
            C.Phase := Ph_En_Sync;
            Ins := Gen_Ins (C, K_Sync, C.Seg_N);
         else
            C.Phase := Ph_Wt_Frame;
            Ins := Want_Ins (Want_Frame);
         end if;
      else
         C.Failed := True;
         if C.Is_End then
            C.Stopped := True;
         end if;
         Begin_Abandon (C, Ins);
      end if;
   end Step_Fr_Write;

   procedure Step_Bs_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Bs_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_Bs_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Bs_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Seg_Synced := True;
         C.Phase := Ph_Pt_Base;
         Ins := Point_Ins (P_Compact_Base, False);
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Abandon (C, Ins);
      end if;
   end Step_Bs_Sync;

   procedure Step_Pt_Base (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Pt_Base and then Valid_Compact (C) and then Outcome_Ok (Ph_Pt_Base, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Pt_Base (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_Wt_End;
         Ins := Want_Ins (Want_End);
      else
         C.Failed := True;
         Begin_Abandon (C, Ins);
      end if;
   end Step_Pt_Base;

   procedure Step_En_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_En_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_En_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_En_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Seg_Synced := True;
         C.Phase := Ph_Pt_End;
         Ins := Point_Ins (P_Compact_Base_End, True);
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Abandon (C, Ins);
      end if;
   end Step_En_Sync;

   procedure Step_Pt_End (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Pt_End and then Valid_Compact (C) and then Outcome_Ok (Ph_Pt_End, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Pt_End (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Phase := Ph_F_Switch;
      Ins := Gen_Ins (C, K_Switch, C.Seg_N);
   end Step_Pt_End;

   ----------------------------------------------------------------------------------------------------------------
   --  The new generation takes over.

   procedure Step_F_Switch (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_F_Switch and then Valid_Compact (C) and then Outcome_Ok (Ph_F_Switch, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_F_Switch (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Switched := True;
      C.Phase := Ph_F_Publish;
      Ins := Term (K_Publish);
   end Step_F_Switch;

   procedure Step_F_Publish (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_F_Publish and then Valid_Compact (C) and then Outcome_Ok (Ph_F_Publish, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_F_Publish (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Phase := Ph_F_Ckpt;
      Ins := Term (K_Checkpoint);
   end Step_F_Publish;

   procedure Step_F_Ckpt (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_F_Ckpt and then Valid_Compact (C) and then Outcome_Ok (Ph_F_Ckpt, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_F_Ckpt (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Ckpt_Ok := True;
         C.Phase := Ph_F_Point_Ckpt;
         Ins := Point_Ins (P_Compact_Checkpoint, True);
      else
         C.Failed := True;
         C.Phase := Ph_F_Head;
         Ins := Head_Ins;
      end if;
   end Step_F_Ckpt;

   procedure Step_F_Point_Ckpt (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_F_Point_Ckpt and then Valid_Compact (C) and then Outcome_Ok (Ph_F_Point_Ckpt, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_F_Point_Ckpt (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Phase := Ph_F_Head;
      Ins := Head_Ins;
   end Step_F_Point_Ckpt;

   procedure Step_F_Head (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_F_Head and then Valid_Compact (C) and then Outcome_Ok (Ph_F_Head, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_F_Head (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      if C.Failed then
         End_Err (C, Ins);
      else
         C.Phase := Ph_Wt_Old;
         Ins := Want_Ins (Want_Old);
      end if;
   end Step_F_Head;

   ----------------------------------------------------------------------------------------------------------------
   --  The old generation.

   procedure Offer_Old (C : in out Compact_Context; X : Offer_Item; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Wt_Old and then Valid_Compact (C) and then Offer_Ok (C, X),
     Post => Offer_Post (C'Old, C, X, Ins);

   procedure Offer_Old (C : in out Compact_Context; X : Offer_Item; Ins : out Instr) is
   begin
      case X.Kind is
         when Of_Old   =>
            C.Old_N := U64 (X.Len);
            C.Old_I := 0;
            if C.Old_N > 0 then
               C.Phase := Ph_Ol_Point;
               Ins := Point_Ins (P_Compact_Delete, True);
            else
               C.Phase := Ph_Ol_Sync_Log;
               Ins := Plain (K_Sync_Dir, R_Log);
            end if;

         when Of_Abort =>
            C.Failed := True;
            End_Err (C, Ins);

         when others   =>
            Ins := Term (K_None);   --  not reached: the precondition
      end case;
   end Offer_Old;

   procedure Step_Ol_Point (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ol_Point and then Valid_Compact (C) and then Outcome_Ok (Ph_Ol_Point, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ol_Point (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Phase := Ph_Ol_Remove;
      Ins := Idx_Ins (K_Remove, R_Old_Seg, C.Old_I);
   end Step_Ol_Point;

   procedure Step_Ol_Remove (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ol_Remove and then Valid_Compact (C) and then Outcome_Ok (Ph_Ol_Remove, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ol_Remove (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Old_I := C.Old_I + 1;
         if C.Old_I < C.Old_N then
            C.Phase := Ph_Ol_Point;
            Ins := Point_Ins (P_Compact_Delete, True);
         else
            C.Phase := Ph_Ol_Sync_Log;
            Ins := Plain (K_Sync_Dir, R_Log);
         end if;
      else
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_Ol_Remove;

   procedure Step_Ol_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ol_Sync_Log and then Valid_Compact (C) and then Outcome_Ok (Ph_Ol_Sync_Log, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ol_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         End_Done (C, Ins);
      else
         C.Stopped := True;
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_Ol_Sync_Log;

   ----------------------------------------------------------------------------------------------------------------
   --  The replacement of the empty segment.

   procedure Step_P_Create (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Create and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Create, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Create (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_P_Write;
         Ins := Header_Ins (C, True);
      else
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_P_Create;

   procedure Step_P_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Write and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Write, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Write (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_P_Sync;
         Ins := Temp_Ins (C, K_Sync);
      else
         C.Failed := True;
         Begin_Cleanup (C, True, Ins);
      end if;
   end Step_P_Write;

   procedure Step_P_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Sync and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Sync, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Sync (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Work_Synced := True;
         C.Phase := Ph_P_Rename;
         Ins := Temp_Ins (C, K_Rename);
      else
         C.Stopped := True;
         C.Failed := True;
         Begin_Cleanup (C, False, Ins);
      end if;
   end Step_P_Sync;

   procedure Step_P_Rename (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Rename and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Rename, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Rename (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Work := R_None;
         C.Phase := Ph_P_Switch;
         Ins := Temp_Ins (C, K_Switch);
      else
         C.Failed := True;
         Begin_Cleanup (C, True, Ins);
      end if;
   end Step_P_Rename;

   procedure Step_P_Switch (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Switch and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Switch, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Switch (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Switched := True;
      C.Hdr_Durable := C.Work_Synced;
      C.Work_Synced := False;
      C.Seg_End := Header_Len;
      C.Phase := Ph_P_Sync_Log;
      Ins := Plain (K_Sync_Dir, R_Log);
   end Step_P_Switch;

   procedure Step_P_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Sync_Log and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Sync_Log, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Sync_Log (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_P_Sync_Root;
         Ins := Plain (K_Sync_Dir, R_Root);
      else
         C.Stopped := True;
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_P_Sync_Log;

   procedure Step_P_Sync_Root (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_P_Sync_Root and then Valid_Compact (C) and then Outcome_Ok (Ph_P_Sync_Root, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_P_Sync_Root (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Name_Durable := True;
         End_Done (C, Ins);
      else
         C.Stopped := True;
         C.Failed := True;
         End_Err (C, Ins);
      end if;
   end Step_P_Sync_Root;

   ----------------------------------------------------------------------------------------------------------------
   --  The cleanup of a file that failed, and the close of the segments that stay open.

   procedure Step_Cl_Close (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Cl_Close and then Valid_Compact (C) and then Outcome_Ok (Ph_Cl_Close, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Cl_Close (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      if C.Clean_Remove then
         C.Clean_Remove := False;
         Begin_Remove (C, Ins);
      else
         C.Work := R_None;
         Begin_Abandon (C, Ins);
      end if;
   end Step_Cl_Close;

   procedure Step_Cl_Remove (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Cl_Remove and then Valid_Compact (C) and then Outcome_Ok (Ph_Cl_Remove, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Cl_Remove (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Work := R_None;
      Begin_Abandon (C, Ins);
   end Step_Cl_Remove;

   procedure Step_Ab_Close (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Ab_Close and then Valid_Compact (C) and then Outcome_Ok (Ph_Ab_Close, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   procedure Step_Ab_Close (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      if C.Ab_I < C.Seg_N then
         C.Ab_I := C.Ab_I + 1;
         Ins := Instr'(Gen_Ins (C, K_Close, C.Ab_I) with delta Ignore => True);
      else
         End_Err (C, Ins);
      end if;
   end Step_Ab_Close;

   ----------------------------------------------------------------------------------------------------------------
   --  The entries.

   procedure Begin_Compact (C : out Compact_Context; X : Compact_In; Ins : out Instr) is
   begin
      C := Compact_Context'(Cfg => X, others => <>);
      if X.Replace then
         C.Phase := Ph_P_Create;
         C.Work := R_Seg_Temp;
         Ins := Temp_Ins (C, K_Create);
      elsif X.N_Other > 0 then
         C.Phase := Ph_Rm_Remove;
         Ins := Idx_Ins (K_Remove, R_Other_Seg, 0);
      elsif X.Files then
         C.Phase := Ph_Wt_Object;
         Ins := Want_Ins (Want_Object);
      else
         C.Phase := Ph_G_Create;
         C.Work := R_Gen_Seg;
         Ins := Gen_Ins (C, K_Create, 1);
      end if;
   end Begin_Compact;

   procedure Next (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr) is
   begin
      case C.Phase is
         when Ph_Idle | Ph_Wt_Object | Ph_Wt_Dir | Ph_Wt_Frame | Ph_Wt_End | Ph_Wt_Old =>
            Ins := Term (K_None);   --  not reached: the precondition

         when Ph_Rm_Remove     =>
            Step_Rm_Remove (C, O, Ins);

         when Ph_Rm_Sync_Log   =>
            Step_Rm_Sync_Log (C, O, Ins);

         when Ph_Ob_Create     =>
            Step_Ob_Create (C, O, Ins);

         when Ph_Ob_Write      =>
            Step_Ob_Write (C, O, Ins);

         when Ph_Ob_Sync       =>
            Step_Ob_Sync (C, O, Ins);

         when Ph_Ob_Close      =>
            Step_Ob_Close (C, O, Ins);

         when Ph_Ob_Rename     =>
            Step_Ob_Rename (C, O, Ins);

         when Ph_Dr_Sync       =>
            Step_Dr_Sync (C, O, Ins);

         when Ph_G_Create      =>
            Step_G_Create (C, O, Ins);

         when Ph_G_Write       =>
            Step_G_Write (C, O, Ins);

         when Ph_G_Sync        =>
            Step_G_Sync (C, O, Ins);

         when Ph_G_Sync_Log    =>
            Step_G_Sync_Log (C, O, Ins);

         when Ph_Ro_Sync       =>
            Step_Ro_Sync (C, O, Ins);

         when Ph_Fr_Write      =>
            Step_Fr_Write (C, O, Ins);

         when Ph_Bs_Sync       =>
            Step_Bs_Sync (C, O, Ins);

         when Ph_Pt_Base       =>
            Step_Pt_Base (C, O, Ins);

         when Ph_En_Sync       =>
            Step_En_Sync (C, O, Ins);

         when Ph_Pt_End        =>
            Step_Pt_End (C, O, Ins);

         when Ph_F_Switch      =>
            Step_F_Switch (C, O, Ins);

         when Ph_F_Publish     =>
            Step_F_Publish (C, O, Ins);

         when Ph_F_Ckpt        =>
            Step_F_Ckpt (C, O, Ins);

         when Ph_F_Point_Ckpt  =>
            Step_F_Point_Ckpt (C, O, Ins);

         when Ph_F_Head        =>
            Step_F_Head (C, O, Ins);

         when Ph_Ol_Point      =>
            Step_Ol_Point (C, O, Ins);

         when Ph_Ol_Remove     =>
            Step_Ol_Remove (C, O, Ins);

         when Ph_Ol_Sync_Log   =>
            Step_Ol_Sync_Log (C, O, Ins);

         when Ph_P_Create      =>
            Step_P_Create (C, O, Ins);

         when Ph_P_Write       =>
            Step_P_Write (C, O, Ins);

         when Ph_P_Sync        =>
            Step_P_Sync (C, O, Ins);

         when Ph_P_Rename      =>
            Step_P_Rename (C, O, Ins);

         when Ph_P_Switch      =>
            Step_P_Switch (C, O, Ins);

         when Ph_P_Sync_Log    =>
            Step_P_Sync_Log (C, O, Ins);

         when Ph_P_Sync_Root   =>
            Step_P_Sync_Root (C, O, Ins);

         when Ph_Cl_Close      =>
            Step_Cl_Close (C, O, Ins);

         when Ph_Cl_Remove     =>
            Step_Cl_Remove (C, O, Ins);

         when Ph_Ab_Close      =>
            Step_Ab_Close (C, O, Ins);
      end case;
   end Next;

   procedure Offer (C : in out Compact_Context; X : Offer_Item; Ins : out Instr) is
   begin
      case C.Phase is
         when Ph_Wt_Object =>
            Offer_Object (C, X, Ins);

         when Ph_Wt_Dir    =>
            Offer_Dir (C, X, Ins);

         when Ph_Wt_Frame  =>
            Offer_Frame (C, X, Ins);

         when Ph_Wt_End    =>
            Offer_End (C, X, Ins);

         when Ph_Wt_Old    =>
            Offer_Old (C, X, Ins);

         when others       =>
            Ins := Term (K_None);   --  not reached: the precondition
      end case;
   end Offer;
end Core.Compact_Order;
