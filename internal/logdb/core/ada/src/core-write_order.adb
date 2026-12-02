package body Core.Write_Order with SPARK_Mode is
   ----------------------------------------------------------------------------------------------------------------
   --  The instructions.

   function Obj_Ins (K : Instr_Kind; I : Offset) return Instr
   is (Instr'(Kind => K, Role => R_Obj_Temp, Index => U64 (I), others => <>));

   function Plain (K : Instr_Kind; R : Role_Kind) return Instr
   is (Instr'(Kind => K, Role => R, others => <>));

   --  An instruction on the segment that the next record goes in.
   function Cur_Ins (C : Context; K : Instr_Kind) return Instr
   is (Instr'(Kind => K, Role => R_Cur_Seg, Gen => C.Seg_Gen, Seg => C.Seg_Index, First => C.Seg_First, others => <>));

   function Dir_Ins (K : Instr_Kind; E : Dir_Entry) return Instr
   is (Instr'(Kind => K, Role => R_Obj_Dir, Index => U64 (E.Dir), others => <>));

   function Term (K : Instr_Kind) return Instr
   is (Instr'(Kind => K, others => <>));

   --  The segment of a rollover, or the temporary file of a replacement of the current one.
   function Seg_Ins (C : Context; Inp : Inputs; K : Instr_Kind; R : Role_Kind) return Instr
   is (if R = R_New_Seg
       then
         Instr'(Kind => K, Role => R, Gen => C.Seg_Gen, Seg => C.Seg_Index + 1, First => Inp.Commit.Seq, others => <>)
       else Instr'(Kind => K, Role => R, Gen => C.Seg_Gen, Seg => C.Seg_Index, First => C.Seg_First, others => <>));

   function Header_Ins (C : Context; Inp : Inputs; R : Role_Kind) return Instr
   is (Instr'(Seg_Ins (C, Inp, K_Write, R) with delta What => W_Seg_Header, Size => Header_Len));

   --  An instruction on the file under work that Go does not look at the outcome of.
   function Work_Ins (C : Context; Inp : Inputs; K : Instr_Kind) return Instr
   is (case C.Work is
         when R_Obj_Temp               => Obj_Ins (K, C.I),
         when R_New_Seg | R_Seg_Temp   => Seg_Ins (C, Inp, K, C.Work),
         when others                   => Term (K));

   function Cleanup_Ins (C : Context; Inp : Inputs; K : Instr_Kind) return Instr
   is (Instr'(Work_Ins (C, Inp, K) with delta Ignore => True));

   --  The fields that a step that changes only the work of a commit leaves.
   function Kept (Old : Context; Nw : Context) return Boolean
   is (Nw.Stopped = Old.Stopped
       and then Nw.Seg_Gen = Old.Seg_Gen
       and then Nw.Seg_Index = Old.Seg_Index
       and then Nw.Seg_First = Old.Seg_First
       and then Nw.Seg_End = Old.Seg_End
       and then Nw.Seg_Recs = Old.Seg_Recs
       and then Nw.Seg_Ver = Old.Seg_Ver
       and then Nw.Hdr_Durable = Old.Hdr_Durable
       and then Nw.Name_Durable = Old.Name_Durable
       and then Nw.Known = Old.Known
       and then Nw.I = Old.I
       and then Nw.D = Old.D
       and then Nw.Objs_Dirty = Old.Objs_Dirty
       and then Nw.Cut = Old.Cut
       and then Nw.Torn = Old.Torn
       and then (if Nw.Work_Synced then Old.Work_Synced)
       and then (if Nw.Log_Synced then Old.Log_Synced));

   function Kept_Frame (Old : Context; Nw : Context) return Boolean
   is (Nw.Frame_Dirty = Old.Frame_Dirty and then Nw.Rec_Synced = Old.Rec_Synced);

   function Step_Pre (C : Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ph : Phase_Kind) return Boolean
   is (C.Phase = Ph and then Valid_Ctx (C, Inp, Tab) and then Outcome_Ok (Ph, O));

   ----------------------------------------------------------------------------------------------------------------
   --  What the steps share.

   --  The operation ends: Done, Fail (the first error) or Stop (the last one).
   procedure End_Op (C : in out Context; K : Instr_Kind; Ins : out Instr);

   procedure End_Op (C : in out Context; K : Instr_Kind; Ins : out Instr) is
   begin
      C.Phase := Ph_Idle;
      Ins := Term (K);
   end End_Op;

   --  The file under work is closed, and perhaps removed, and then the operation ends (Fail, or Stop if S).
   procedure Begin_Cleanup
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; Remove : Boolean; S : Boolean; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C, Inp)
       and then Commit_Ok (C, Inp, Tab)
       and then Ready (C)
       and then Room (C, Inp)
       and then Pre_Frame (C)
       and then Work_Ok (C, Inp, Tab)
       and then C.Stopped = S
       and then (if S then not Remove),
     Post =>
       C = (C'Old with delta Phase => Ph_Cl_Close, Clean_Remove => Remove, Clean_Stop => S)
       and then Ins = Cleanup_Ins (C'Old, Inp, K_Close);

   procedure Begin_Cleanup
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; Remove : Boolean; S : Boolean; Ins : out Instr)
   is
      pragma Unreferenced (Tab);
   begin
      C.Phase := Ph_Cl_Close;
      C.Clean_Remove := Remove;
      C.Clean_Stop := S;
      Ins := Cleanup_Ins (C, Inp, K_Close);
   end Begin_Cleanup;

   --  The file under work has been closed: it is removed, and then the operation fails.
   procedure Begin_Remove (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C, Inp)
       and then Commit_Ok (C, Inp, Tab)
       and then Live_Room (C, Inp)
       and then Pre_Frame (C)
       and then Work_Ok (C, Inp, Tab),
     Post =>
       C = (C'Old with delta Phase => Ph_Cl_Remove, Clean_Remove => False, Clean_Stop => False)
       and then Ins = Cleanup_Ins (C'Old, Inp, K_Remove);

   procedure Begin_Remove (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr) is
      pragma Unreferenced (Tab);
   begin
      C.Phase := Ph_Cl_Remove;
      C.Clean_Remove := False;
      C.Clean_Stop := False;
      Ins := Cleanup_Ins (C, Inp, K_Remove);
   end Begin_Remove;

   --  The frame is cut off the segment, and synced, before the operation ends.
   procedure Begin_Undo (C : in out Context; Ins : out Instr)
   with
     Post =>
       C = (C'Old with delta Phase => Ph_U_Truncate)
       and then Ins = Instr'(Cur_Ins (C'Old, K_Truncate) with delta Off => C'Old.Seg_End);

   procedure Begin_Undo (C : in out Context; Ins : out Instr) is
   begin
      C.Phase := Ph_U_Truncate;
      Ins := Instr'(Cur_Ins (C, K_Truncate) with delta Off => C.Seg_End);
   end Begin_Undo;

   --  The record: the frame goes after the last record of the segment.
   procedure Emit_Frame (C : in out Context; Inp : Inputs; Ins : out Instr)
   with
     Pre  => Live_Room (C, Inp),
     Post =>
       C = (C'Old with delta Phase => Ph_C_Frame, Frame_Dirty => True, Rec_Synced => False)
       and then Is_Frame (Ins)
       and then Ins.Role = R_Cur_Seg;

   procedure Emit_Frame (C : in out Context; Inp : Inputs; Ins : out Instr) is
   begin
      C.Phase := Ph_C_Frame;
      C.Frame_Dirty := True;
      C.Rec_Synced := False;
      Ins :=
        Instr'
          (Kind => K_Write,
           Role => R_Cur_Seg,
           What => W_Frame,
           Off  => C.Seg_End,
           Size => Inp.Commit.Frame_Len,
           Gen  => C.Seg_Gen,
           Seg  => C.Seg_Index,
           First => C.Seg_First,
           others => <>);
   end Emit_Frame;

   --  The segment is replaced by one of this program's version: its temporary file is made.
   procedure Begin_Replace (C : in out Context; Inp : Inputs; Ins : out Instr)
   with
     Post =>
       C =
       (C'Old with delta Phase => Ph_P_Create, Work => R_Seg_Temp, Work_Synced => False, Log_Synced => False)
       and then Ins = Seg_Ins (C'Old, Inp, K_Create, R_Seg_Temp);

   procedure Begin_Replace (C : in out Context; Inp : Inputs; Ins : out Instr) is
   begin
      C.Phase := Ph_P_Create;
      C.Work := R_Seg_Temp;
      C.Work_Synced := False;
      C.Log_Synced := False;
      Ins := Seg_Ins (C, Inp, K_Create, R_Seg_Temp);
   end Begin_Replace;

   --  The commit goes on in a new segment: it is made.
   procedure Begin_Rollover (C : in out Context; Inp : Inputs; Ins : out Instr)
   with
     Post =>
       C =
       (C'Old with delta Phase => Ph_R_Create, Work => R_New_Seg, Work_Synced => False, Log_Synced => False)
       and then Ins = Seg_Ins (C'Old, Inp, K_Create, R_New_Seg);

   procedure Begin_Rollover (C : in out Context; Inp : Inputs; Ins : out Instr) is
   begin
      C.Phase := Ph_R_Create;
      C.Work := R_New_Seg;
      C.Work_Synced := False;
      C.Log_Synced := False;
      Ins := Seg_Ins (C, Inp, K_Create, R_New_Seg);
   end Begin_Rollover;

   --  The segment is of this version: the frame goes in it, unless the limit says a new segment.
   procedure Size_Check (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C, Inp)
       and then Commit_Ok (C, Inp, Tab)
       and then Live_Room (C, Inp)
       and then Objs_Done (C, Inp, Tab)
       and then No_Frame (C)
       and then (if C.Seg_Recs then C.Seg_Index <= Max_Seg_Index),
     Post =>
       Valid_Ctx (C, Inp, Tab)
       and then Kept (C'Old, C)
       and then C.Phase /= Ph_Idle
       and then ((Ins.Kind = K_Create
                  and then Ins.Role = R_New_Seg
                  and then Kept_Frame (C'Old, C)
                  and then not C.Work_Synced
                  and then not C.Log_Synced)
                 or else (Is_Frame (Ins)
                          and then Ins.Role = R_Cur_Seg
                          and then C.Frame_Dirty
                          and then not C.Rec_Synced));

   procedure Size_Check (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr) is
      pragma Unreferenced (Tab);
   begin
      if C.Seg_Recs and then I64 (C.Seg_End + Inp.Commit.Frame_Len) > Inp.Commit.Limit then
         Begin_Rollover (C, Inp, Ins);
      else
         Emit_Frame (C, Inp, Ins);
      end if;
   end Size_Check;

   --  The objects are done: the segment is of this program's version, or it is replaced or left for a new one.
   procedure Seg_Check (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C, Inp)
       and then Commit_Ok (C, Inp, Tab)
       and then Live_Room (C, Inp)
       and then Objs_Done (C, Inp, Tab)
       and then Pre_Frame (C),
     Post =>
       Valid_Ctx (C, Inp, Tab)
       and then Kept (C'Old, C)
       and then C.Phase /= Ph_Idle
       and then ((Ins.Kind = K_Create
                  and then Ins.Role in R_New_Seg | R_Seg_Temp
                  and then Kept_Frame (C'Old, C)
                  and then not C.Work_Synced
                  and then not C.Log_Synced)
                 or else (Is_Frame (Ins)
                          and then Ins.Role = R_Cur_Seg
                          and then C.Frame_Dirty
                          and then not C.Rec_Synced));

   procedure Seg_Check (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr) is
   begin
      if Seg_Old (C, Inp) then
         if C.Seg_Recs then
            Begin_Rollover (C, Inp, Ins);
         else
            Begin_Replace (C, Inp, Ins);
         end if;
      else
         Size_Check (C, Inp, Tab, Ins);
      end if;
   end Seg_Check;

   --  After the files of the objects: objects/ and then the directories are synced, in the order of the table, and
   --  then the point update:objects comes.
   procedure After_Objects (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C, Inp)
       and then Commit_Ok (C, Inp, Tab)
       and then Live_Room (C, Inp)
       and then Pre_Frame (C)
       and then C.I = Inp.Commit.N
       and then C.D = 0,
     Post =>
       Valid_Ctx (C, Inp, Tab)
       and then Kept (C'Old, C)
       and then Kept_Frame (C'Old, C)
       and then C.Phase /= Ph_Idle
       and then Ins.Kind in K_Sync_Dir | K_Point
       and then (if Ins.Kind = K_Sync_Dir and then Ins.Role = R_Obj_Dir then not C.Objs_Dirty);

   procedure After_Objects (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr) is
      pragma Unreferenced (Inp);
   begin
      if C.Objs_Dirty then
         C.Phase := Ph_C_Sync_Objects;
         Ins := Plain (K_Sync_Dir, R_Objects);
      elsif Tab'Length > 0 then
         C.Phase := Ph_C_Sync_Dir;
         Ins := Dir_Ins (K_Sync_Dir, Tab (0));
      else
         C.Phase := Ph_C_Point_Objects;
         Ins := Instr'(Kind => K_Point, Point => P_Objects, others => <>);
      end if;
   end After_Objects;

   --  The next object of the commit: its directory is made if it is the first in it and not known to be durable, and
   --  then its temporary file. After the last object, After_Objects.
   procedure Start_Object (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr)
   with
     Pre  =>
       Base_Ok (C, Inp)
       and then Commit_Ok (C, Inp, Tab)
       and then Live_Room (C, Inp)
       and then Pre_Frame (C)
       and then C.D = 0,
     Post =>
       Valid_Ctx (C, Inp, Tab)
       and then C.Stopped = C'Old.Stopped
       and then C.Seg_Gen = C'Old.Seg_Gen
       and then C.Seg_Index = C'Old.Seg_Index
       and then C.Seg_First = C'Old.Seg_First
       and then C.Seg_End = C'Old.Seg_End
       and then C.Seg_Recs = C'Old.Seg_Recs
       and then C.Seg_Ver = C'Old.Seg_Ver
       and then C.Hdr_Durable = C'Old.Hdr_Durable
       and then C.Name_Durable = C'Old.Name_Durable
       and then C.Known = C'Old.Known
       and then C.I = C'Old.I
       and then C.D = C'Old.D
       and then C.Frame_Dirty = C'Old.Frame_Dirty
       and then C.Rec_Synced = C'Old.Rec_Synced
       and then (if C'Old.Objs_Dirty then C.Objs_Dirty)
       and then (if C.Work_Synced then C'Old.Work_Synced)
       and then (if C.Log_Synced then C'Old.Log_Synced)
       and then C.Phase /= Ph_Idle
       and then Ins.Kind in K_Mkdir | K_Create | K_Sync_Dir | K_Point
       and then (if Ins.Kind = K_Mkdir then C.Objs_Dirty)
       and then (if Ins.Kind = K_Create then not C.Work_Synced and then not C.Log_Synced)
       and then (if Ins.Kind = K_Sync_Dir and then Ins.Role = R_Obj_Dir then not C.Objs_Dirty);

   procedure Start_Object (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr) is
   begin
      if C.I = Inp.Commit.N then
         After_Objects (C, Inp, Tab, Ins);
         return;
      end if;
      if C.T < Tab'Length and then Tab (C.T).First = C.I then
         declare
            E : constant Dir_Entry := Tab (C.T);
         begin
            C.T := C.T + 1;
            if not C.Known (E.Dir) then
               C.Objs_Dirty := True;
               C.Phase := Ph_C_Mkdir;
               Ins := Dir_Ins (K_Mkdir, E);
               return;
            end if;
         end;
      end if;
      C.Phase := Ph_C_Create;
      C.Work := R_Obj_Temp;
      C.Work_Synced := False;
      C.Log_Synced := False;
      Ins := Obj_Ins (K_Create, C.I);
   end Start_Object;

   --  The directories of the table become known to be durable: objects/ was synced with OK after they were made.
   procedure Add_Dirs (K : in out Dir_Set; Tab : Dir_Table)
   with
     Pre  => Tab'First = 0 and then Tab'Length <= Max_Dirs,
     Post => (for all B in Byte => K (B) = (K'Old (B) or else Dir_In (Tab, B)));

   procedure Add_Dirs (K : in out Dir_Set; Tab : Dir_Table) is
      Start : constant Dir_Set := K;
   begin
      for T in Tab'Range loop
         K := With_Dir (K, Tab (T).Dir);
         pragma Loop_Invariant
           (for all B in Byte => K (B) = (Start (B) or else (for some U in 0 .. T => Tab (U).Dir = B)));
      end loop;
   end Add_Dirs;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of Open.

   procedure Step_O_Remove (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_O_Remove), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_O_Remove (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         if C.Cut >= 0 then
            C.Phase := Ph_O_Truncate;
            Ins := Instr'(Cur_Ins (C, K_Truncate) with delta Off => Offset (C.Cut));
         else
            C.Phase := Ph_O_Sync;
            Ins := Cur_Ins (C, K_Sync);
         end if;
      else
         C.Stopped := True;
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_O_Remove;

   procedure Step_O_Truncate (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_O_Truncate), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_O_Truncate (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_O_Sync;
         Ins := Cur_Ins (C, K_Sync);
      else
         C.Stopped := True;
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_O_Truncate;

   procedure Step_O_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_O_Sync), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_O_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Hdr_Durable := True;
         C.Phase := Ph_O_Sync_Log;
         Ins := Plain (K_Sync_Dir, R_Log);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_O_Sync;

   procedure Step_O_Sync_Log (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_O_Sync_Log), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_O_Sync_Log (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Name_Durable := True;
         C.Phase := Ph_O_Publish;
         Ins := Term (K_Publish);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_O_Sync_Log;

   procedure Step_O_Publish (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_O_Publish), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_O_Publish (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab, O);
   begin
      C.Phase := Ph_O_Head;
      Ins := Instr'(Kind => K_Head_Write, Role => R_Head, Ignore => True, Count => True, others => <>);
   end Step_O_Publish;

   procedure Step_O_Head (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_O_Head), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_O_Head (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab, O);
   begin
      End_Op (C, K_Done, Ins);
   end Step_O_Head;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of Close.

   procedure Step_X_Head_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_X_Head_Write), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_X_Head_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_X_Head_Sync;
         Ins := Plain (K_Head_Sync, R_Head);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_X_Head_Write;

   procedure Step_X_Head_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_X_Head_Sync), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_X_Head_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         End_Op (C, K_Done, Ins);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_X_Head_Sync;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of a commit: the files of the objects.

   procedure Step_C_Mkdir (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Mkdir), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Mkdir (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_C_Create;
         C.Work := R_Obj_Temp;
         C.Work_Synced := False;
         C.Log_Synced := False;
         Ins := Obj_Ins (K_Create, C.I);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_C_Mkdir;

   procedure Step_C_Create (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Create), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Create (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_C_Write;
         C.Work := R_Obj_Temp;
         C.Work_Synced := False;
         Ins := Instr'(Obj_Ins (K_Write, C.I) with delta What => W_Obj_Data);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_C_Create;

   procedure Step_C_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Write), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_C_Sync;
         Ins := Obj_Ins (K_Sync, C.I);
      else
         Begin_Cleanup (C, Inp, Tab, True, False, Ins);
      end if;
   end Step_C_Write;

   procedure Step_C_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Sync), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Work_Synced := True;
         C.Phase := Ph_C_Close;
         Ins := Obj_Ins (K_Close, C.I);
      else
         C.Stopped := True;
         Begin_Cleanup (C, Inp, Tab, False, True, Ins);
      end if;
   end Step_C_Sync;

   procedure Step_C_Close (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Close), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Close (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_C_Rename;
         Ins := Obj_Ins (K_Rename, C.I);
      else
         Begin_Remove (C, Inp, Tab, Ins);
      end if;
   end Step_C_Close;

   procedure Step_C_Rename (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Rename), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Rename (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.I := C.I + 1;
         C.Work := R_None;
         C.Work_Synced := False;
         Start_Object (C, Inp, Tab, Ins);
      else
         Begin_Remove (C, Inp, Tab, Ins);
      end if;
   end Step_C_Rename;

   procedure Step_C_Sync_Objects (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Sync_Objects), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Sync_Objects
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   is
   begin
      if O = O_Ok then
         Add_Dirs (C.Known, Tab);
         C.Objs_Dirty := False;
         After_Objects (C, Inp, Tab, Ins);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_C_Sync_Objects;

   procedure Step_C_Sync_Dir (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Sync_Dir), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Sync_Dir (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp);
   begin
      if O = O_Ok then
         C.D := C.D + 1;
         if C.D < Tab'Length then
            Ins := Dir_Ins (K_Sync_Dir, Tab (C.D));
         else
            C.Phase := Ph_C_Point_Objects;
            Ins := Instr'(Kind => K_Point, Point => P_Objects, others => <>);
         end if;
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_C_Sync_Dir;

   procedure Step_C_Point_Objects (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Point_Objects), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Point_Objects
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   is
   begin
      if O = O_Ok then
         Seg_Check (C, Inp, Tab, Ins);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_C_Point_Objects;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of a rollover.

   procedure Step_R_Create (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_R_Create), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_R_Create (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_R_Write;
         C.Work := R_New_Seg;
         C.Work_Synced := False;
         Ins := Header_Ins (C, Inp, R_New_Seg);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_R_Create;

   procedure Step_R_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_R_Write), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_R_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_R_Sync;
         Ins := Seg_Ins (C, Inp, K_Sync, R_New_Seg);
      else
         Begin_Cleanup (C, Inp, Tab, True, False, Ins);
      end if;
   end Step_R_Write;

   procedure Step_R_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_R_Sync), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_R_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Work_Synced := True;
         C.Phase := Ph_R_Sync_Log;
         Ins := Plain (K_Sync_Dir, R_Log);
      else
         C.Stopped := True;
         Begin_Cleanup (C, Inp, Tab, False, True, Ins);
      end if;
   end Step_R_Sync;

   procedure Step_R_Sync_Log (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_R_Sync_Log), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_R_Sync_Log (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Log_Synced := True;
         C.Phase := Ph_R_Switch;
         Ins := Seg_Ins (C, Inp, K_Switch, R_New_Seg);
      else
         C.Stopped := True;
         Begin_Cleanup (C, Inp, Tab, False, True, Ins);
      end if;
   end Step_R_Sync_Log;

   procedure Step_R_Switch (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_R_Switch), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_R_Switch (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      C.Hdr_Durable := C.Work_Synced;
      C.Name_Durable := C.Log_Synced;
      C.Seg_Index := C.Seg_Index + 1;
      C.Seg_First := Inp.Commit.Seq;
      C.Seg_End := Header_Len;
      C.Seg_Recs := False;
      C.Seg_Ver := Inp.P.Current;
      C.Work := R_None;
      C.Work_Synced := False;
      C.Log_Synced := False;
      Size_Check (C, Inp, Tab, Ins);
   end Step_R_Switch;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of a replacement.

   procedure Step_P_Create (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Create), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Create (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_P_Write;
         C.Work := R_Seg_Temp;
         C.Work_Synced := False;
         Ins := Header_Ins (C, Inp, R_Seg_Temp);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_P_Create;

   procedure Step_P_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Write), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Write (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_P_Sync;
         Ins := Seg_Ins (C, Inp, K_Sync, R_Seg_Temp);
      else
         Begin_Cleanup (C, Inp, Tab, True, False, Ins);
      end if;
   end Step_P_Write;

   procedure Step_P_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Sync), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Work_Synced := True;
         C.Phase := Ph_P_Rename;
         Ins := Seg_Ins (C, Inp, K_Rename, R_Seg_Temp);
      else
         C.Stopped := True;
         Begin_Cleanup (C, Inp, Tab, False, True, Ins);
      end if;
   end Step_P_Sync;

   procedure Step_P_Rename (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Rename), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Rename (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Phase := Ph_P_Switch;
         Ins := Seg_Ins (C, Inp, K_Switch, R_Seg_Temp);
      else
         Begin_Cleanup (C, Inp, Tab, True, False, Ins);
      end if;
   end Step_P_Rename;

   procedure Step_P_Switch (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Switch), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Switch (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Tab, O);
   begin
      C.Hdr_Durable := C.Work_Synced;
      C.Name_Durable := False;
      C.Seg_End := Header_Len;
      C.Seg_Recs := False;
      C.Seg_Ver := Inp.P.Current;
      C.Phase := Ph_P_Sync_Log;
      Ins := Plain (K_Sync_Dir, R_Log);
   end Step_P_Switch;

   procedure Step_P_Sync_Log (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Sync_Log), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Sync_Log (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Log_Synced := True;
         C.Phase := Ph_P_Sync_Root;
         Ins := Plain (K_Sync_Dir, R_Root);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_P_Sync_Log;

   procedure Step_P_Sync_Root (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_P_Sync_Root), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_P_Sync_Root (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      if O = O_Ok then
         C.Name_Durable := C.Log_Synced;
         C.Work := R_None;
         C.Work_Synced := False;
         C.Log_Synced := False;
         Size_Check (C, Inp, Tab, Ins);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_P_Sync_Root;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of the record.

   procedure Step_C_Frame (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Frame), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Frame (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_C_Point_Written;
         Ins := Instr'(Kind => K_Point, Point => P_Written, others => <>);
      else
         Begin_Undo (C, Ins);
      end if;
   end Step_C_Frame;

   procedure Step_C_Point_Written (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Point_Written), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Point_Written
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_C_Sync_Rec;
         Ins := Cur_Ins (C, K_Sync);
      else
         Begin_Undo (C, Ins);
      end if;
   end Step_C_Point_Written;

   procedure Step_C_Sync_Rec (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Sync_Rec), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Sync_Rec (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Rec_Synced := True;
         C.Frame_Dirty := False;
         C.Phase := Ph_C_Point_Synced;
         Ins := Instr'(Kind => K_Point, Point => P_Synced, Ignore => True, others => <>);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_C_Sync_Rec;

   procedure Step_C_Point_Synced (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Point_Synced), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Point_Synced
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   is
      pragma Unreferenced (Inp, Tab, O);
   begin
      C.Phase := Ph_C_Publish;
      Ins := Term (K_Publish);
   end Step_C_Point_Synced;

   procedure Step_C_Publish (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Publish), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Publish (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Tab, O);
   begin
      C.Seg_End := C.Seg_End + Inp.Commit.Frame_Len;
      C.Seg_Recs := True;
      C.Phase := Ph_C_Point_Published;
      Ins := Instr'(Kind => K_Point, Point => P_Published, Ignore => True, others => <>);
   end Step_C_Publish;

   procedure Step_C_Point_Published
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Point_Published), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Point_Published
     (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   is
      pragma Unreferenced (Inp, Tab, O);
   begin
      C.Phase := Ph_C_Head;
      Ins := Instr'(Kind => K_Head_Write, Role => R_Head, Ignore => True, Count => True, others => <>);
   end Step_C_Point_Published;

   procedure Step_C_Head (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_C_Head), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_C_Head (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab, O);
   begin
      End_Op (C, K_Done, Ins);
   end Step_C_Head;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps of the undo and of the cleanup.

   procedure Step_U_Truncate (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_U_Truncate), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_U_Truncate (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Phase := Ph_U_Sync;
         Ins := Cur_Ins (C, K_Sync);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_U_Truncate;

   procedure Step_U_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_U_Sync), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_U_Sync (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab);
   begin
      if O = O_Ok then
         C.Frame_Dirty := False;
         End_Op (C, K_Fail, Ins);
      else
         C.Stopped := True;
         End_Op (C, K_Stop, Ins);
      end if;
   end Step_U_Sync;

   procedure Step_Cl_Close (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_Cl_Close), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_Cl_Close (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (O);
   begin
      if C.Clean_Remove then
         Begin_Remove (C, Inp, Tab, Ins);
      elsif C.Clean_Stop then
         End_Op (C, K_Stop, Ins);
      else
         End_Op (C, K_Fail, Ins);
      end if;
   end Step_Cl_Close;

   procedure Step_Cl_Remove (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with Pre => Step_Pre (C, Inp, Tab, O, Ph_Cl_Remove), Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);

   procedure Step_Cl_Remove (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
      pragma Unreferenced (Inp, Tab, O);
   begin
      End_Op (C, K_Fail, Ins);
   end Step_Cl_Remove;

   ----------------------------------------------------------------------------------------------------------------
   --  The entries.

   procedure Next (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr) is
   begin
      case C.Phase is
         when Ph_Idle               =>
            Ins := Null_Instr;

         when Ph_O_Remove           =>
            Step_O_Remove (C, Inp, Tab, O, Ins);

         when Ph_O_Truncate         =>
            Step_O_Truncate (C, Inp, Tab, O, Ins);

         when Ph_O_Sync             =>
            Step_O_Sync (C, Inp, Tab, O, Ins);

         when Ph_O_Sync_Log         =>
            Step_O_Sync_Log (C, Inp, Tab, O, Ins);

         when Ph_O_Publish          =>
            Step_O_Publish (C, Inp, Tab, O, Ins);

         when Ph_O_Head             =>
            Step_O_Head (C, Inp, Tab, O, Ins);

         when Ph_C_Mkdir            =>
            Step_C_Mkdir (C, Inp, Tab, O, Ins);

         when Ph_C_Create           =>
            Step_C_Create (C, Inp, Tab, O, Ins);

         when Ph_C_Write            =>
            Step_C_Write (C, Inp, Tab, O, Ins);

         when Ph_C_Sync             =>
            Step_C_Sync (C, Inp, Tab, O, Ins);

         when Ph_C_Close            =>
            Step_C_Close (C, Inp, Tab, O, Ins);

         when Ph_C_Rename           =>
            Step_C_Rename (C, Inp, Tab, O, Ins);

         when Ph_C_Sync_Objects     =>
            Step_C_Sync_Objects (C, Inp, Tab, O, Ins);

         when Ph_C_Sync_Dir         =>
            Step_C_Sync_Dir (C, Inp, Tab, O, Ins);

         when Ph_C_Point_Objects    =>
            Step_C_Point_Objects (C, Inp, Tab, O, Ins);

         when Ph_R_Create           =>
            Step_R_Create (C, Inp, Tab, O, Ins);

         when Ph_R_Write            =>
            Step_R_Write (C, Inp, Tab, O, Ins);

         when Ph_R_Sync             =>
            Step_R_Sync (C, Inp, Tab, O, Ins);

         when Ph_R_Sync_Log         =>
            Step_R_Sync_Log (C, Inp, Tab, O, Ins);

         when Ph_R_Switch           =>
            Step_R_Switch (C, Inp, Tab, O, Ins);

         when Ph_P_Create           =>
            Step_P_Create (C, Inp, Tab, O, Ins);

         when Ph_P_Write            =>
            Step_P_Write (C, Inp, Tab, O, Ins);

         when Ph_P_Sync             =>
            Step_P_Sync (C, Inp, Tab, O, Ins);

         when Ph_P_Rename           =>
            Step_P_Rename (C, Inp, Tab, O, Ins);

         when Ph_P_Switch           =>
            Step_P_Switch (C, Inp, Tab, O, Ins);

         when Ph_P_Sync_Log         =>
            Step_P_Sync_Log (C, Inp, Tab, O, Ins);

         when Ph_P_Sync_Root        =>
            Step_P_Sync_Root (C, Inp, Tab, O, Ins);

         when Ph_C_Frame            =>
            Step_C_Frame (C, Inp, Tab, O, Ins);

         when Ph_C_Point_Written    =>
            Step_C_Point_Written (C, Inp, Tab, O, Ins);

         when Ph_C_Sync_Rec         =>
            Step_C_Sync_Rec (C, Inp, Tab, O, Ins);

         when Ph_C_Point_Synced     =>
            Step_C_Point_Synced (C, Inp, Tab, O, Ins);

         when Ph_C_Publish          =>
            Step_C_Publish (C, Inp, Tab, O, Ins);

         when Ph_C_Point_Published  =>
            Step_C_Point_Published (C, Inp, Tab, O, Ins);

         when Ph_C_Head             =>
            Step_C_Head (C, Inp, Tab, O, Ins);

         when Ph_U_Truncate         =>
            Step_U_Truncate (C, Inp, Tab, O, Ins);

         when Ph_U_Sync             =>
            Step_U_Sync (C, Inp, Tab, O, Ins);

         when Ph_Cl_Close           =>
            Step_Cl_Close (C, Inp, Tab, O, Ins);

         when Ph_Cl_Remove          =>
            Step_Cl_Remove (C, Inp, Tab, O, Ins);

         when Ph_X_Head_Write       =>
            Step_X_Head_Write (C, Inp, Tab, O, Ins);

         when Ph_X_Head_Sync        =>
            Step_X_Head_Sync (C, Inp, Tab, O, Ins);
      end case;
   end Next;

   procedure Begin_Open (C : out Context; Inp : Inputs; O : Open_In; Ins : out Instr) is
      pragma Unreferenced (Inp);
   begin
      C := Null_Context;
      C.Seg_Gen := O.Gen;
      C.Seg_Index := O.Index;
      C.Seg_First := O.First;
      C.Seg_End := O.End_Off;
      C.Seg_Recs := O.Has_Records;
      C.Seg_Ver := O.Version;
      C.Cut := O.Cut;
      C.Torn := O.Torn;
      if O.Torn > 0 then
         C.Phase := Ph_O_Remove;
         Ins := Instr'(Kind => K_Remove, Role => R_Torn_Seg, Gen => O.Gen, Seg => O.Torn, others => <>);
      elsif O.Cut >= 0 then
         C.Phase := Ph_O_Truncate;
         Ins := Instr'(Cur_Ins (C, K_Truncate) with delta Off => Offset (O.Cut));
      else
         C.Phase := Ph_O_Sync;
         Ins := Cur_Ins (C, K_Sync);
      end if;
   end Begin_Open;

   procedure Begin_Commit (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr) is
   begin
      if C.Stopped or else Inp.Commit.Go_Stopped then
         C.Stopped := True;
         Ins := Term (K_Stop);
         return;
      end if;
      C.I := 0;
      C.T := 0;
      C.D := 0;
      C.Work := R_None;
      C.Objs_Dirty := False;
      C.Work_Synced := False;
      C.Log_Synced := False;
      C.Rec_Synced := False;
      C.Frame_Dirty := False;
      C.Clean_Remove := False;
      C.Clean_Stop := False;
      Start_Object (C, Inp, Tab, Ins);
   end Begin_Commit;

   procedure Begin_Close (C : in out Context; Inp : Inputs; Go_Stopped : Boolean; Ins : out Instr) is
      pragma Unreferenced (Inp);
   begin
      if C.Stopped or else Go_Stopped then
         C.Stopped := True;
         Ins := Term (K_Done);
         return;
      end if;
      C.Phase := Ph_X_Head_Write;
      Ins := Plain (K_Head_Write, R_Head);
   end Begin_Close;

   procedure Adopt (C : in out Context; Inp : Inputs; A : Adopt_In) is
      pragma Unreferenced (Inp);
   begin
      C.Seg_Gen := A.Gen;
      C.Seg_Index := A.Index;
      C.Seg_First := A.First;
      C.Seg_End := A.End_Off;
      C.Seg_Recs := A.Has_Records;
      C.Seg_Ver := A.Version;
      C.Hdr_Durable := True;
      C.Name_Durable := True;
   end Adopt;
end Core.Write_Order;
