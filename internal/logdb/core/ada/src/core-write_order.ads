with Core.Compact_Order;
with Core.Failures;
with Core.Write_Model;

--  The write order of the engine (go_write.go commit and apply, segment.go, db.go Close) as a step protocol: the core
--  returns the next instruction, Go does what it says and answers with the outcome, and the context that the core
--  fills in is all that is kept between two calls. Go keeps the I/O, the names, the salts and the bytes, and the checks
--  of the state in memory (docs 3.6).
--
--  What the steps prove (each is a postcondition of every step, in Step_Post; Begin_Open, Begin_Commit and Begin_Close
--  carry the first, and Adopt_Compacted keeps the context valid):
--    Instr_Of: the instruction that a step returns is the one that the phase it enters waits for: its kind, its file
--             (the object, the directory, the segment and its identity), its offset and its length; an end is Done,
--             Fail or Stop and nothing else. So a sync that sets a flag is the sync of that file.
--    Seg_Kept: the segment that the next record goes in, and where it ends, change only where a segment is switched to
--             or a record is published, by the amounts that are known.
--    Rule_Order: each step of a file comes only after the one before it, with its OK: a file is written before it is
--             synced, synced before it is closed and renamed, and switched to only after the syncs that name it; the
--             record is written, synced and published in that order.
--    Rule_6:  Stopped never turns False; a failed stopping instruction sets it; while it is set the instruction is
--             a close or an end, never a write; an end is Stop only when it is set, and is Fail while it is set only in
--             Open's remove and truncate.
--    Rule_5a: a rename comes only when the file under work was synced with OK after its last write (Work_Synced:
--             set by an OK sync, cleared by the instruction that writes the file).
--    Rule_5b: the frame comes only when every object file of the commit was renamed with OK (I), every directory of the
--             table was synced with OK after the last rename (D), and objects/ was synced with OK after the last
--             mkdir (Objs_Dirty); every directory of the table is known at the frame, and becomes known durable only at
--             the OK sync of objects/ (Known).
--    Rule_5c: the frame comes only when the header and the name of the current segment are durable (Hdr_Durable,
--             Name_Durable: set only by the OK syncs of Open, of a rollover or of a replacement, or by Adopt_Compacted,
--             from the compaction that proved them).
--    Rule_Commit_Point: the publish of a commit comes only after the OK sync of its record (Rec_Synced); after a
--             failed frame or an aborted update:written, a truncate to the old end and its sync come before the end.
--  That Go does what the instructions say, and what the outcomes mean (a sync that returned OK makes the file durable;
--  a failed sync makes nothing durable), is not proved: it is the model of the file system (docs 3.5, 3.6).
package Core.Write_Order with SPARK_Mode, Pure is
   use Core.Write_Model;
   use type Failures.I64;

   subtype I64 is Failures.I64;

   Max_Frame_Len : constant := 2**32;   --  far above a frame (the bound of a record body is 2**28)
   Header_Len    : constant := 64;      --  the header of a segment
   Max_Seg_Index : constant := 2**62;

   --  What Go passes with every call of a commit: its object files in the order of tx.ops, the length of its frame,
   --  its sequence number, the limit of a segment, and whether Go's engine has stopped.
   type Commit_In is record
      N          : Offset;
      Frame_Len  : Offset;
      Seq        : U64;
      Limit      : I64;
      Go_Stopped : Boolean;
   end record;

   Null_Commit : constant Commit_In := (N => 0, Frame_Len => 1, Seq => 0, Limit => 0, Go_Stopped => False);

   function Commit_In_Ok (X : Commit_In) return Boolean
   is (X.N <= Max_Len and then X.Frame_Len >= 1 and then X.Frame_Len <= Max_Frame_Len);

   type Inputs is record
      P      : Params;
      Commit : Commit_In;
   end record;

   --  The segment that the next record goes in, as Open leaves it (End_Off is Cut if there is a cut), and the
   --  segment that maintenance has left. A segment has records exactly when its end is past its header.
   type Open_In is record
      Gen         : U64;
      Index       : U64;
      First       : U64;
      End_Off     : Offset;
      Cut         : I64;
      Torn        : U64;
      Version     : U32;
      Has_Records : Boolean;
   end record;

   type Adopt_In is record
      Gen         : U64;
      Index       : U64;
      First       : U64;
      End_Off     : Offset;
      Version     : U32;
      Has_Records : Boolean;
   end record;

   function Seg_In_Ok (Gen : U64; Index : U64; End_Off : Offset; Version : U32) return Boolean
   is (Gen >= 1
       and then Index >= 1
       and then Index <= Max_Seg_Index
       and then End_Off >= Header_Len
       and then End_Off <= Max_Len
       and then Version >= 1);

   function Open_In_Ok (X : Open_In) return Boolean
   is (Seg_In_Ok (X.Gen, X.Index, X.End_Off, X.Version)
       and then X.Cut >= -1
       and then X.Cut <= Max_Len
       and then (if X.Cut >= 0 then X.Cut >= Header_Len and then X.Cut = I64 (X.End_Off))
       and then (if X.Torn > 0 then X.Torn <= Max_Seg_Index)
       and then X.Has_Records = (X.End_Off > Header_Len));

   function Adopt_In_Ok (X : Adopt_In) return Boolean
   is (Seg_In_Ok (X.Gen, X.Index, X.End_Off, X.Version) and then X.Has_Records = (X.End_Off > Header_Len));

   --  Each phase is the instruction that is waiting for its outcome (Ph_Idle: none).
   type Phase_Kind is
     (Ph_Idle,
      --  Open
      Ph_O_Remove,
      Ph_O_Truncate,
      Ph_O_Sync,
      Ph_O_Sync_Log,
      Ph_O_Publish,
      Ph_O_Head,
      --  commit: the object files
      Ph_C_Mkdir,
      Ph_C_Create,
      Ph_C_Write,
      Ph_C_Sync,
      Ph_C_Close,
      Ph_C_Rename,
      Ph_C_Sync_Objects,
      Ph_C_Sync_Dir,
      Ph_C_Point_Objects,
      --  commit: a rollover
      Ph_R_Create,
      Ph_R_Write,
      Ph_R_Sync,
      Ph_R_Sync_Log,
      Ph_R_Switch,
      --  commit: a replacement of the segment
      Ph_P_Create,
      Ph_P_Write,
      Ph_P_Sync,
      Ph_P_Rename,
      Ph_P_Switch,
      Ph_P_Sync_Log,
      Ph_P_Sync_Root,
      --  commit: the record
      Ph_C_Frame,
      Ph_C_Point_Written,
      Ph_C_Sync_Rec,
      Ph_C_Point_Synced,
      Ph_C_Publish,
      Ph_C_Point_Published,
      Ph_C_Head,
      --  commit: the undo of a record that failed, and the cleanup of a file that failed
      Ph_U_Truncate,
      Ph_U_Sync,
      Ph_Cl_Close,
      Ph_Cl_Remove,
      --  Close
      Ph_X_Head_Write,
      Ph_X_Head_Sync);

   type Op_Kind is (Op_None, Op_Open, Op_Commit, Op_Close);

   function Op_Of (Ph : Phase_Kind) return Op_Kind
   is (case Ph is
         when Ph_Idle                        => Op_None,
         when Ph_O_Remove .. Ph_O_Head       => Op_Open,
         when Ph_C_Mkdir .. Ph_Cl_Remove     => Op_Commit,
         when Ph_X_Head_Write | Ph_X_Head_Sync => Op_Close);

   --  What the context keeps: scalars only, and a set of 256 flags.
   type Context is record
      Phase        : Phase_Kind := Ph_Idle;
      Stopped      : Boolean := False;
      --  the segment that the next record goes in
      Seg_Gen      : U64 := 0;
      Seg_Index    : U64 := 0;
      Seg_First    : U64 := 0;
      Seg_End      : Offset := 0;
      Seg_Recs     : Boolean := False;
      Seg_Ver      : U32 := 0;
      Hdr_Durable  : Boolean := False;
      Name_Durable : Boolean := False;
      Known        : Dir_Set := No_Dirs;
      --  Open
      Cut          : I64 := -1;
      Torn         : U64 := 0;
      --  a commit
      I            : Offset := 0;       --  the object under work (the object files renamed, when none is)
      T            : Offset := 0;       --  the entries of the table that have been started
      D            : Offset := 0;       --  the directories that have been synced
      Work         : Role_Kind := R_None;
      Objs_Dirty   : Boolean := False;  --  a directory was made, and objects/ has not been synced since
      Work_Synced  : Boolean := False;  --  the file under work was synced with OK after its last write
      Log_Synced   : Boolean := False;  --  log/ was synced with OK after the file under work was made
      Rec_Synced   : Boolean := False;  --  the record was synced with OK
      Frame_Dirty  : Boolean := False;  --  a frame was written, and neither synced nor cut
      Clean_Remove : Boolean := False;
      Clean_Stop   : Boolean := False;
   end record;

   Null_Context : constant Context :=
     (Phase        => Ph_Idle,
      Stopped      => False,
      Seg_Gen      => 0,
      Seg_Index    => 0,
      Seg_First    => 0,
      Seg_End      => 0,
      Seg_Recs     => False,
      Seg_Ver      => 0,
      Hdr_Durable  => False,
      Name_Durable => False,
      Known        => [others => False],
      Cut          => -1,
      Torn         => 0,
      I            => 0,
      T            => 0,
      D            => 0,
      Work         => R_None,
      Objs_Dirty   => False,
      Work_Synced  => False,
      Log_Synced   => False,
      Rec_Synced   => False,
      Frame_Dirty  => False,
      Clean_Remove => False,
      Clean_Stop   => False);

   function Seg_Old (C : Context; Inp : Inputs) return Boolean
   is (C.Seg_Ver /= Inp.P.Current);

   function Ready (C : Context) return Boolean
   is (C.Hdr_Durable and then C.Name_Durable);

   --  The files of the objects are in place, and the directories are synced.
   function Objs_Done (C : Context; Inp : Inputs; Tab : Dir_Table) return Boolean
   is (C.I = Inp.Commit.N and then C.D = Tab'Length and then not C.Objs_Dirty);

   --  The numbers of a commit are in the bounds of the inputs.
   function Commit_Ok (C : Context; Inp : Inputs; Tab : Dir_Table) return Boolean
   is (Commit_In_Ok (Inp.Commit)
       and then Table_Ok (Tab, Inp.Commit.N)
       and then C.I <= Inp.Commit.N
       and then C.T <= Tab'Length
       and then C.D <= Tab'Length
       and then C.Seg_Index <= Max_Seg_Index + 1);

   --  A commit that goes on: not stopped, and its segment is durable.
   function Live (C : Context) return Boolean
   is (not C.Stopped and then Ready (C));

   --  The frame fits the offsets of the segment.
   function Room (C : Context; Inp : Inputs) return Boolean
   is (C.Seg_End <= Max_Len - Inp.Commit.Frame_Len);

   function Live_Room (C : Context; Inp : Inputs) return Boolean
   is (Live (C) and then Room (C, Inp));

   --  Nothing of the record has been written.
   function No_Frame (C : Context) return Boolean
   is (not C.Frame_Dirty and then not C.Rec_Synced);

   --  Nothing of the record has been written, and the segment has not been switched in this commit: its index can
   --  still go up by one.
   function Pre_Frame (C : Context) return Boolean
   is (No_Frame (C) and then C.Seg_Index <= Max_Seg_Index);

   --  The file under work is a file of the objects of the commit, or of a segment that the commit makes.
   function Work_Ok (C : Context; Inp : Inputs; Tab : Dir_Table) return Boolean
   is (case C.Work is
         when R_Obj_Temp => C.I < Inp.Commit.N and then C.D = 0,
         when R_New_Seg  => Objs_Done (C, Inp, Tab) and then C.Seg_Recs and then C.Seg_Index <= Max_Seg_Index,
         when R_Seg_Temp => Objs_Done (C, Inp, Tab) and then not C.Seg_Recs,
         when others     => False);

   --  The numbers that every phase has in bounds.
   function Base_Ok (C : Context; Inp : Inputs) return Boolean
   is (Valid (Inp.P)
       and then C.Seg_End >= Header_Len
       and then C.Seg_End <= Max_Len
       and then C.Seg_Recs = (C.Seg_End > Header_Len)
       and then C.Cut >= -1
       and then C.Cut <= Max_Len);

   --  The entries of the table that have been started have their directories known, unless one was made and objects/
   --  has not been synced since; the next entry starts a later object (Strict) or this one at the earliest.
   function Started_Ok (C : Context; Tab : Dir_Table; Strict : Boolean) return Boolean
   is (Tab'First = 0
       and then C.T <= Tab'Length
       and then (C.T = Tab'Length
                 or else (if Strict then Tab (C.T).First > C.I else Tab (C.T).First >= C.I))
       and then (C.Objs_Dirty or else (for all J in Tab'Range => (if J < C.T then C.Known (Tab (J).Dir)))));

   function Phase_Ok (C : Context; Inp : Inputs; Tab : Dir_Table) return Boolean
   is (case C.Phase is
         when Ph_Idle                          =>
           (C.Stopped or else Ready (C)) and then (if C.Frame_Dirty then C.Stopped),
         when Ph_O_Remove                      => not C.Stopped and then not C.Frame_Dirty and then C.Torn >= 1,
         when Ph_O_Truncate                    => not C.Stopped and then not C.Frame_Dirty and then C.Cut >= 0,
         when Ph_O_Sync                        => not C.Stopped and then not C.Frame_Dirty,
         when Ph_O_Sync_Log                    => not C.Stopped and then not C.Frame_Dirty and then C.Hdr_Durable,
         when Ph_O_Publish | Ph_O_Head         => Live (C) and then not C.Frame_Dirty,
         when Ph_X_Head_Write | Ph_X_Head_Sync => Live (C) and then not C.Frame_Dirty,
         when others                           =>
           Commit_Ok (C, Inp, Tab)
           and then Started_Ok (C, Tab, True)
           and then (case C.Phase is
                       when Ph_C_Mkdir                              =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Objs_Dirty
                         and then C.I < Inp.Commit.N
                         and then C.T >= 1
                         and then C.D = 0,
                       when Ph_C_Create                             =>
                         Live_Room (C, Inp) and then Pre_Frame (C) and then C.I < Inp.Commit.N and then C.D = 0,
                       when Ph_C_Write | Ph_C_Sync                  =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_Obj_Temp
                         and then C.I < Inp.Commit.N
                         and then C.D = 0
                         and then not C.Work_Synced,
                       when Ph_C_Close | Ph_C_Rename                =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_Obj_Temp
                         and then C.I < Inp.Commit.N
                         and then C.D = 0
                         and then C.Work_Synced,
                       when Ph_C_Sync_Objects                       =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.I = Inp.Commit.N
                         and then C.D = 0
                         and then C.Objs_Dirty,
                       when Ph_C_Sync_Dir                           =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.I = Inp.Commit.N
                         and then C.D < Tab'Length
                         and then not C.Objs_Dirty,
                       when Ph_C_Point_Objects                      =>
                         Live_Room (C, Inp) and then Pre_Frame (C) and then Objs_Done (C, Inp, Tab),
                       when Ph_R_Create                             =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then Objs_Done (C, Inp, Tab)
                         and then C.Seg_Recs
                         and then C.Seg_Index <= Max_Seg_Index,
                       when Ph_R_Write | Ph_R_Sync                  =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_New_Seg
                         and then Work_Ok (C, Inp, Tab)
                         and then not C.Work_Synced,
                       when Ph_R_Sync_Log                           =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_New_Seg
                         and then Work_Ok (C, Inp, Tab)
                         and then C.Work_Synced,
                       when Ph_R_Switch                             =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_New_Seg
                         and then Work_Ok (C, Inp, Tab)
                         and then C.Work_Synced
                         and then C.Log_Synced,
                       when Ph_P_Create                             =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then Objs_Done (C, Inp, Tab)
                         and then not C.Seg_Recs,
                       when Ph_P_Write | Ph_P_Sync                  =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_Seg_Temp
                         and then Work_Ok (C, Inp, Tab)
                         and then not C.Work_Synced,
                       when Ph_P_Rename | Ph_P_Switch               =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then C.Work = R_Seg_Temp
                         and then Work_Ok (C, Inp, Tab)
                         and then C.Work_Synced,
                       when Ph_P_Sync_Log                           =>
                         not C.Stopped
                         and then Room (C, Inp)
                         and then C.Hdr_Durable
                         and then not C.Name_Durable
                         and then Pre_Frame (C)
                         and then Objs_Done (C, Inp, Tab)
                         and then not C.Seg_Recs
                         and then C.Work_Synced,
                       when Ph_P_Sync_Root                          =>
                         not C.Stopped
                         and then Room (C, Inp)
                         and then C.Hdr_Durable
                         and then not C.Name_Durable
                         and then Pre_Frame (C)
                         and then Objs_Done (C, Inp, Tab)
                         and then not C.Seg_Recs
                         and then C.Log_Synced,
                       when Ph_C_Frame | Ph_C_Point_Written | Ph_C_Sync_Rec | Ph_U_Truncate | Ph_U_Sync =>
                         Live_Room (C, Inp)
                         and then Objs_Done (C, Inp, Tab)
                         and then C.Frame_Dirty
                         and then not C.Rec_Synced,
                       when Ph_C_Point_Synced | Ph_C_Publish        =>
                         Live_Room (C, Inp)
                         and then Objs_Done (C, Inp, Tab)
                         and then C.Rec_Synced
                         and then not C.Frame_Dirty,
                       when Ph_C_Point_Published | Ph_C_Head        =>
                         Live (C)
                         and then Objs_Done (C, Inp, Tab)
                         and then C.Rec_Synced
                         and then not C.Frame_Dirty,
                       when Ph_Cl_Close                             =>
                         Ready (C)
                         and then Room (C, Inp)
                         and then Pre_Frame (C)
                         and then Work_Ok (C, Inp, Tab)
                         and then (C.Stopped = C.Clean_Stop)
                         and then (if C.Clean_Stop then not C.Clean_Remove),
                       when Ph_Cl_Remove                            =>
                         Live_Room (C, Inp)
                         and then Pre_Frame (C)
                         and then Work_Ok (C, Inp, Tab)
                         and then not C.Clean_Stop,
                       when others                                  => False));

   --  Where the context can be used with these inputs and this table of directories.
   function Valid_Ctx (C : Context; Inp : Inputs; Tab : Dir_Table) return Boolean
   is (Base_Ok (C, Inp) and then Phase_Ok (C, Inp, Tab));

   --  What the outcome of the instruction that is waiting can be: a point is Ok or Aborted, a marker Ok, the rest Ok
   --  or Failed.
   function Outcome_Ok (Ph : Phase_Kind; O : Outcome_Kind) return Boolean
   is (case Ph is
         when Ph_Idle                                                                                  => False,
         when Ph_C_Point_Objects | Ph_C_Point_Written | Ph_C_Point_Synced | Ph_C_Point_Published    =>
           O /= O_Failed,
         when Ph_O_Publish | Ph_C_Publish | Ph_R_Switch | Ph_P_Switch                                   =>
           O = O_Ok,
         when others                                                                                   =>
           O /= O_Aborted);

   --  The instructions that stop the engine when they fail (docs 3.5): the syncs, and the undo.
   function Stops (Ph : Phase_Kind) return Boolean
   is (Ph
       in Ph_O_Sync
        | Ph_O_Sync_Log
        | Ph_C_Sync
        | Ph_C_Sync_Objects
        | Ph_C_Sync_Dir
        | Ph_R_Sync
        | Ph_R_Sync_Log
        | Ph_P_Sync
        | Ph_P_Sync_Log
        | Ph_P_Sync_Root
        | Ph_C_Sync_Rec
        | Ph_U_Truncate
        | Ph_U_Sync);

   function Is_Frame (Ins : Instr) return Boolean
   is (Ins.Kind = K_Write and then Ins.What = W_Frame);

   --  The instructions, as the steps build them and as the phases wait for them (Instr_Of).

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

   function Point_Ins (P : Point_Kind; Ignore : Boolean) return Instr
   is (Instr'(Kind => K_Point, Point => P, Ignore => Ignore, others => <>));

   --  The head write that Go does not look at the outcome of, and counts if it fails.
   function Head_Ins return Instr
   is (Instr'(Kind => K_Head_Write, Role => R_Head, Ignore => True, Count => True, others => <>));

   --  The segment of a rollover, or the temporary file of a replacement of the current one.
   function Seg_Ins (C : Context; Inp : Inputs; K : Instr_Kind; R : Role_Kind) return Instr
   is (if R = R_New_Seg
       then
         Instr'(Kind => K, Role => R, Gen => C.Seg_Gen, Seg => C.Seg_Index + 1, First => Inp.Commit.Seq, others => <>)
       else Instr'(Kind => K, Role => R, Gen => C.Seg_Gen, Seg => C.Seg_Index, First => C.Seg_First, others => <>));

   function Header_Ins (C : Context; Inp : Inputs; R : Role_Kind) return Instr
   is (Instr'(Seg_Ins (C, Inp, K_Write, R) with delta What => W_Seg_Header, Size => Header_Len));

   --  The frame goes after the last record of the segment.
   function Frame_Ins (C : Context; Inp : Inputs) return Instr
   is (Instr'
         (Kind   => K_Write,
          Role   => R_Cur_Seg,
          What   => W_Frame,
          Off    => C.Seg_End,
          Size   => Inp.Commit.Frame_Len,
          Gen    => C.Seg_Gen,
          Seg    => C.Seg_Index,
          First  => C.Seg_First,
          others => <>));

   --  An instruction on the file under work that Go does not look at the outcome of.
   function Work_Ins (C : Context; Inp : Inputs; K : Instr_Kind) return Instr
   is (case C.Work is
         when R_Obj_Temp             => Obj_Ins (K, C.I),
         when R_New_Seg | R_Seg_Temp => Seg_Ins (C, Inp, K, C.Work),
         when others                 => Term (K));

   function Cleanup_Ins (C : Context; Inp : Inputs; K : Instr_Kind) return Instr
   is (Instr'(Work_Ins (C, Inp, K) with delta Ignore => True));

   --  The instruction that each phase waits for: the one that the step which enters the phase returns, in the context
   --  that it leaves.
   function Instr_Of (C : Context; Inp : Inputs; Tab : Dir_Table) return Instr
   is (case C.Phase is
         when Ph_Idle                =>
           Null_Instr,
         when Ph_O_Remove            =>
           Instr'(Kind => K_Remove, Role => R_Torn_Seg, Gen => C.Seg_Gen, Seg => C.Torn, others => <>),
         when Ph_O_Truncate          =>
           (if C.Cut >= 0 and then C.Cut <= Max_Len
            then Instr'(Cur_Ins (C, K_Truncate) with delta Off => Offset (C.Cut))
            else Null_Instr),
         when Ph_O_Sync              =>
           Cur_Ins (C, K_Sync),
         when Ph_O_Sync_Log          =>
           Plain (K_Sync_Dir, R_Log),
         when Ph_O_Publish           =>
           Term (K_Publish),
         when Ph_O_Head              =>
           Head_Ins,
         when Ph_C_Mkdir             =>
           (if Tab'First = 0 and then C.T >= 1 and then C.T <= Tab'Length
            then Dir_Ins (K_Mkdir, Tab (C.T - 1))
            else Null_Instr),
         when Ph_C_Create            =>
           Obj_Ins (K_Create, C.I),
         when Ph_C_Write             =>
           Instr'(Obj_Ins (K_Write, C.I) with delta What => W_Obj_Data),
         when Ph_C_Sync              =>
           Obj_Ins (K_Sync, C.I),
         when Ph_C_Close             =>
           Obj_Ins (K_Close, C.I),
         when Ph_C_Rename            =>
           Obj_Ins (K_Rename, C.I),
         when Ph_C_Sync_Objects      =>
           Plain (K_Sync_Dir, R_Objects),
         when Ph_C_Sync_Dir          =>
           (if Tab'First = 0 and then C.D < Tab'Length then Dir_Ins (K_Sync_Dir, Tab (C.D)) else Null_Instr),
         when Ph_C_Point_Objects     =>
           Point_Ins (P_Objects, False),
         when Ph_R_Create            =>
           Seg_Ins (C, Inp, K_Create, R_New_Seg),
         when Ph_R_Write             =>
           Header_Ins (C, Inp, R_New_Seg),
         when Ph_R_Sync              =>
           Seg_Ins (C, Inp, K_Sync, R_New_Seg),
         when Ph_R_Sync_Log          =>
           Plain (K_Sync_Dir, R_Log),
         when Ph_R_Switch            =>
           Seg_Ins (C, Inp, K_Switch, R_New_Seg),
         when Ph_P_Create            =>
           Seg_Ins (C, Inp, K_Create, R_Seg_Temp),
         when Ph_P_Write             =>
           Header_Ins (C, Inp, R_Seg_Temp),
         when Ph_P_Sync              =>
           Seg_Ins (C, Inp, K_Sync, R_Seg_Temp),
         when Ph_P_Rename            =>
           Seg_Ins (C, Inp, K_Rename, R_Seg_Temp),
         when Ph_P_Switch            =>
           Seg_Ins (C, Inp, K_Switch, R_Seg_Temp),
         when Ph_P_Sync_Log          =>
           Plain (K_Sync_Dir, R_Log),
         when Ph_P_Sync_Root         =>
           Plain (K_Sync_Dir, R_Root),
         when Ph_C_Frame             =>
           Frame_Ins (C, Inp),
         when Ph_C_Point_Written     =>
           Point_Ins (P_Written, False),
         when Ph_C_Sync_Rec          =>
           Cur_Ins (C, K_Sync),
         when Ph_C_Point_Synced      =>
           Point_Ins (P_Synced, True),
         when Ph_C_Publish           =>
           Term (K_Publish),
         when Ph_C_Point_Published   =>
           Point_Ins (P_Published, True),
         when Ph_C_Head              =>
           Head_Ins,
         when Ph_U_Truncate          =>
           Instr'(Cur_Ins (C, K_Truncate) with delta Off => C.Seg_End),
         when Ph_U_Sync              =>
           Cur_Ins (C, K_Sync),
         when Ph_Cl_Close            =>
           Cleanup_Ins (C, Inp, K_Close),
         when Ph_Cl_Remove           =>
           Cleanup_Ins (C, Inp, K_Remove),
         when Ph_X_Head_Write        =>
           Plain (K_Head_Write, R_Head),
         when Ph_X_Head_Sync         =>
           Plain (K_Head_Sync, R_Head));

   --  Rule 6: after a stopping instruction failed, no write instruction comes again, and the end says whether Go stops.
   function Rule_6 (Old : Context; Nw : Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Old.Stopped then Nw.Stopped)
       and then (if Stops (Old.Phase) and then O = O_Failed then Nw.Stopped)
       and then (if Nw.Stopped and then not Old.Stopped
                 then
                   O = O_Failed
                   and then (Stops (Old.Phase) or else Old.Phase = Ph_O_Remove or else Old.Phase = Ph_O_Truncate))
       and then (if Nw.Stopped then Ins.Kind in K_Close | K_Done | K_Fail | K_Stop)
       and then not (Nw.Stopped and then Is_Write (Ins.Kind))
       and then (if Ins.Kind = K_Stop then Nw.Stopped)
       and then (if Ins.Kind = K_Fail and then Nw.Stopped then Old.Phase in Ph_O_Remove | Ph_O_Truncate));

   --  Rule 5 (a): the temporary file is renamed only after it was synced, with nothing written since.
   function Rule_5a (Old : Context; Nw : Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Rename then Nw.Work_Synced)
       and then (if Ins.Kind in K_Create | K_Write and then Ins.Role in R_Obj_Temp | R_New_Seg | R_Seg_Temp
                 then not Nw.Work_Synced)
       and then (if Nw.Work_Synced and then not Old.Work_Synced
                 then O = O_Ok and then Old.Phase in Ph_C_Sync | Ph_R_Sync | Ph_P_Sync)
       and then (if Nw.Log_Synced and then not Old.Log_Synced
                 then O = O_Ok and then Old.Phase in Ph_R_Sync_Log | Ph_P_Sync_Log)
       and then (if Ins.Kind = K_Create then not Nw.Log_Synced));

   --  Rule 5 (b): the record is written only after the object files and their directories are durable.
   function Rule_5b
     (Old : Context; Nw : Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Is_Frame (Ins)
        then
          Nw.I = Inp.Commit.N
          and then Nw.D = Tab'Length
          and then not Nw.Objs_Dirty
          and then not Nw.Stopped
          and then (for all J in Tab'Range => Nw.Known (Tab (J).Dir)))
       and then (if Nw.I /= Old.I then Nw.I = Old.I + 1 and then Old.Phase = Ph_C_Rename and then O = O_Ok)
       and then (if Nw.D /= Old.D then Nw.D = Old.D + 1 and then Old.Phase = Ph_C_Sync_Dir and then O = O_Ok)
       and then (if Ins.Kind = K_Rename and then Ins.Role = R_Obj_Temp then Nw.D = 0 and then Nw.I < Inp.Commit.N)
       and then (if Ins.Kind = K_Mkdir then Nw.Objs_Dirty)
       and then (if Ins.Kind = K_Sync_Dir and then Ins.Role = R_Obj_Dir then not Nw.Objs_Dirty)
       and then (if Old.Objs_Dirty and then not Nw.Objs_Dirty then Old.Phase = Ph_C_Sync_Objects and then O = O_Ok)
       and then (if Old.Phase = Ph_C_Sync_Objects and then O = O_Ok
                 then
                   (for all B in Byte => (if Nw.Known (B) then Old.Known (B) or else Dir_In (Tab, B))
                    and then (if Old.Known (B) then Nw.Known (B)))
                 else Nw.Known = Old.Known));

   --  Rule 5 (c): the record is written only in a segment whose header and name are durable.
   function Rule_5c (Old : Context; Nw : Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Is_Frame (Ins) then Nw.Hdr_Durable and then Nw.Name_Durable and then Ins.Role = R_Cur_Seg)
       and then (if Nw.Hdr_Durable and then not Old.Hdr_Durable
                 then
                   O = O_Ok
                   and then (Old.Phase = Ph_O_Sync
                             or else (Old.Phase in Ph_R_Switch | Ph_P_Switch and then Old.Work_Synced)))
       and then (if Nw.Name_Durable and then not Old.Name_Durable
                 then
                   O = O_Ok
                   and then (Old.Phase = Ph_O_Sync_Log
                             or else (Old.Phase in Ph_R_Switch | Ph_P_Sync_Root and then Old.Log_Synced))));

   --  The commit point: the publish of a commit comes only after the OK sync of its record, and a record that failed is
   --  cut and synced before the end.
   function Rule_Commit_Point (Old : Context; Nw : Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Publish and then Nw.Phase = Ph_C_Publish then Nw.Rec_Synced and then not Nw.Frame_Dirty)
       and then (if Nw.Rec_Synced and then not Old.Rec_Synced then O = O_Ok and then Old.Phase = Ph_C_Sync_Rec)
       and then (if Is_Frame (Ins) then not Nw.Rec_Synced and then Nw.Frame_Dirty)
       and then (if (Old.Phase = Ph_C_Frame and then O = O_Failed)
                   or else (Old.Phase = Ph_C_Point_Written and then O = O_Aborted)
                 then
                   Ins.Kind = K_Truncate
                   and then Ins.Role = R_Cur_Seg
                   and then Ins.Off = Old.Seg_End)
       and then (if Old.Phase = Ph_U_Truncate and then O = O_Ok
                 then Ins.Kind = K_Sync and then Ins.Role = R_Cur_Seg)
       and then (if Old.Phase = Ph_U_Sync and then O = O_Ok then Ins.Kind = K_Fail)
       and then (if Ins.Kind in K_Done | K_Fail then not Nw.Frame_Dirty)
       and then (if Old.Frame_Dirty and then not Nw.Frame_Dirty
                 then O = O_Ok and then Old.Phase in Ph_C_Sync_Rec | Ph_U_Sync));

   --  The order of the steps of a file and of a record: each phase comes only after the one before it, with its OK
   --  where the outcome matters. A file is written before it is synced, synced before it is closed, closed before it is
   --  renamed, and switched to only after its names are synced; the record is written, synced and published in that
   --  order.
   function Rule_Order (Old : Context; Nw : Context; O : Outcome_Kind) return Boolean
   is (case Nw.Phase is
         when Ph_O_Truncate                      => Old.Phase = Ph_O_Remove and then O = O_Ok,
         when Ph_O_Sync                          => Old.Phase in Ph_O_Remove | Ph_O_Truncate and then O = O_Ok,
         when Ph_O_Sync_Log                      => Old.Phase = Ph_O_Sync and then O = O_Ok,
         when Ph_O_Publish                       => Old.Phase = Ph_O_Sync_Log and then O = O_Ok,
         when Ph_O_Head                          => Old.Phase = Ph_O_Publish,
         when Ph_C_Write                         => Old.Phase = Ph_C_Create and then O = O_Ok,
         when Ph_C_Sync                          => Old.Phase = Ph_C_Write and then O = O_Ok,
         when Ph_C_Close                         => Old.Phase = Ph_C_Sync and then O = O_Ok,
         when Ph_C_Rename                        => Old.Phase = Ph_C_Close and then O = O_Ok,
         when Ph_R_Create | Ph_P_Create          => Old.Phase = Ph_C_Point_Objects and then O = O_Ok,
         when Ph_R_Write                         => Old.Phase = Ph_R_Create and then O = O_Ok,
         when Ph_R_Sync                          => Old.Phase = Ph_R_Write and then O = O_Ok,
         when Ph_R_Sync_Log                      => Old.Phase = Ph_R_Sync and then O = O_Ok,
         when Ph_R_Switch                        => Old.Phase = Ph_R_Sync_Log and then O = O_Ok,
         when Ph_P_Write                         => Old.Phase = Ph_P_Create and then O = O_Ok,
         when Ph_P_Sync                          => Old.Phase = Ph_P_Write and then O = O_Ok,
         when Ph_P_Rename                        => Old.Phase = Ph_P_Sync and then O = O_Ok,
         when Ph_P_Switch                        => Old.Phase = Ph_P_Rename and then O = O_Ok,
         when Ph_P_Sync_Log                      => Old.Phase = Ph_P_Switch,
         when Ph_P_Sync_Root                     => Old.Phase = Ph_P_Sync_Log and then O = O_Ok,
         when Ph_C_Frame                         =>
           Old.Phase in Ph_C_Point_Objects | Ph_R_Switch | Ph_P_Sync_Root and then O = O_Ok,
         when Ph_C_Point_Written                 => Old.Phase = Ph_C_Frame and then O = O_Ok,
         when Ph_C_Sync_Rec                      => Old.Phase = Ph_C_Point_Written and then O = O_Ok,
         when Ph_C_Point_Synced                  => Old.Phase = Ph_C_Sync_Rec and then O = O_Ok,
         when Ph_C_Publish                       => Old.Phase = Ph_C_Point_Synced,
         when Ph_C_Point_Published               => Old.Phase = Ph_C_Publish,
         when Ph_C_Head                          => Old.Phase = Ph_C_Point_Published,
         when Ph_U_Sync                          => Old.Phase = Ph_U_Truncate and then O = O_Ok,
         when Ph_X_Head_Sync                     => Old.Phase = Ph_X_Head_Write and then O = O_Ok,
         when others                             => True);

   --  The segment that the next record goes in, and where it ends, change only where the commit makes a segment (a
   --  rollover or a replacement switches to it) or publishes a record: the frame, and the cut of an undo, are at the
   --  end of the records.
   function Seg_Kept (Old : Context; Nw : Context; Inp : Inputs) return Boolean
   is (Nw.Seg_Gen = Old.Seg_Gen
       and then (if Old.Phase /= Ph_R_Switch then Nw.Seg_Index = Old.Seg_Index and then Nw.Seg_First = Old.Seg_First)
       and then (if Old.Phase not in Ph_R_Switch | Ph_P_Switch | Ph_C_Publish
                 then Nw.Seg_End = Old.Seg_End and then Nw.Seg_Recs = Old.Seg_Recs and then Nw.Seg_Ver = Old.Seg_Ver)
       and then (case Old.Phase is
                   when Ph_R_Switch  =>
                     Nw.Seg_Index = Old.Seg_Index + 1
                     and then Nw.Seg_First = Inp.Commit.Seq
                     and then Nw.Seg_End = Header_Len
                     and then not Nw.Seg_Recs,
                   when Ph_P_Switch  => Nw.Seg_End = Header_Len and then not Nw.Seg_Recs,
                   when Ph_C_Publish => Nw.Seg_End - Old.Seg_End = Inp.Commit.Frame_Len and then Nw.Seg_Recs,
                   when others       => True));

   function Step_Post
     (Old : Context; Nw : Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : Instr) return Boolean
   is (Valid_Ctx (Nw, Inp, Tab)
       and then Ins.Kind /= K_None
       and then Rule_6 (Old, Nw, O, Ins)
       and then Rule_5a (Old, Nw, O, Ins)
       and then Rule_5b (Old, Nw, Inp, Tab, O, Ins)
       and then Rule_5c (Old, Nw, O, Ins)
       and then Rule_Commit_Point (Old, Nw, O, Ins)
       and then Rule_Order (Old, Nw, O)
       and then Seg_Kept (Old, Nw, Inp)
       and then (if Ins.Kind in K_Done | K_Fail | K_Stop
                 then Nw.Phase = Ph_Idle and then Ins = Term (Ins.Kind)
                 else Nw.Phase /= Ph_Idle and then Ins = Instr_Of (Nw, Inp, Tab)));

   --  Open begins, with the segment that the next record goes in: the instruction is the first of its cleanup.
   procedure Begin_Open (C : out Context; Inp : Inputs; O : Open_In; Ins : out Instr)
   with
     Pre  => Valid (Inp.P) and then Open_In_Ok (O),
     Post =>
       Valid_Ctx (C, Inp, Empty_Table)
       and then not C.Stopped
       and then Ins.Kind in K_Remove | K_Truncate | K_Sync
       and then C.Phase /= Ph_Idle
       and then Ins = Instr_Of (C, Inp, Empty_Table)
       and then C.Seg_Gen = O.Gen
       and then C.Seg_Index = O.Index
       and then C.Seg_First = O.First
       and then C.Seg_End = O.End_Off
       and then not C.Hdr_Durable
       and then not C.Name_Durable
       and then C.Known = No_Dirs;

   --  A commit begins: its object files in the order of tx.ops, the table of their directories, and the first
   --  instruction. Go's stop, or the context's, ends it without I/O.
   procedure Begin_Commit (C : in out Context; Inp : Inputs; Tab : Dir_Table; Ins : out Instr)
   with
     Pre  =>
       C.Phase = Ph_Idle
       and then Valid_Ctx (C, Inp, Tab)
       and then Commit_In_Ok (Inp.Commit)
       and then Table_Ok (Tab, Inp.Commit.N)
       and then Room (C, Inp)
       and then C.Seg_Index <= Max_Seg_Index,
     Post =>
       Valid_Ctx (C, Inp, Tab)
       and then Ins.Kind /= K_None
       and then C.Stopped = (C'Old.Stopped or else Inp.Commit.Go_Stopped)
       and then (if C.Stopped
                 then Ins.Kind = K_Stop and then C.Phase = Ph_Idle
                 else
                   Ins.Kind in K_Mkdir | K_Create | K_Sync_Dir | K_Point
                   and then C.Phase /= Ph_Idle
                   and then Ins = Instr_Of (C, Inp, Tab))
       and then not Is_Frame (Ins)
       and then C.Known = C'Old.Known
       and then C.Seg_Gen = C'Old.Seg_Gen
       and then C.Seg_Index = C'Old.Seg_Index
       and then C.Seg_End = C'Old.Seg_End
       and then C.Hdr_Durable = C'Old.Hdr_Durable
       and then C.Name_Durable = C'Old.Name_Durable
       and then C.Frame_Dirty = C'Old.Frame_Dirty;

   --  Close's head: Go's stop, or the context's, ends it without I/O.
   procedure Begin_Close (C : in out Context; Inp : Inputs; Go_Stopped : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase = Ph_Idle and then Valid_Ctx (C, Inp, Empty_Table),
     Post =>
       Valid_Ctx (C, Inp, Empty_Table)
       and then C.Stopped = (C'Old.Stopped or else Go_Stopped)
       and then (if C.Stopped
                 then Ins.Kind = K_Done and then C.Phase = Ph_Idle
                 else
                   Ins.Kind = K_Head_Write
                   and then C.Phase = Ph_X_Head_Write
                   and then Ins = Instr_Of (C, Inp, Empty_Table))
       and then C.Known = C'Old.Known
       and then C.Seg_Gen = C'Old.Seg_Gen
       and then C.Seg_Index = C'Old.Seg_Index
       and then C.Seg_End = C'Old.Seg_End
       and then C.Hdr_Durable = C'Old.Hdr_Durable
       and then C.Name_Durable = C'Old.Name_Durable;

   --  Where the writer is, against the compaction K that it takes up: a compaction makes a generation after the one
   --  that it began from (Old_Gen), so the writer, whose segment is of that generation or an earlier one, only goes
   --  forward; the replacement of the empty segment is of the writer's own segment, which is still of an older
   --  version, without records. So the same compaction is not taken twice, and an earlier one not after a later one.
   function Compact_Fits (C : Context; Inp : Inputs; K : Core.Compact_Order.Compact_Context) return Boolean
   is (if K.Cfg.Replace
       then
         C.Seg_Gen = Core.Compact_Order.Last_Gen (K)
         and then C.Seg_Index = Core.Compact_Order.Last_Index (K)
         and then C.Seg_Ver /= Inp.P.Current
         and then not C.Seg_Recs
       else C.Seg_Gen <= K.Cfg.Old_Gen);

   --  A compaction has left a new last segment: its own context says that the writer is switched to it and that its
   --  header and name are durable (Core.Compact_Order.Adoptable), and Go's values are that context's. The context goes
   --  on in it, with the flags that the compaction proved, not that Go says; whether it has stopped does not change.
   --  The writer is not turned back (Compact_Fits): its generation grows, or stays for the replacement.
   procedure Adopt_Compacted
     (C : in out Context; Inp : Inputs; K : Core.Compact_Order.Compact_Context; A : Adopt_In)
   with
     Pre  =>
       C.Phase = Ph_Idle
       and then Valid_Ctx (C, Inp, Empty_Table)
       and then Adopt_In_Ok (A)
       and then Core.Compact_Order.Valid_Compact (K)
       and then Core.Compact_Order.Adoptable (K)
       and then Compact_Fits (C, Inp, K)
       and then A.Gen = Core.Compact_Order.Last_Gen (K)
       and then A.Index = Core.Compact_Order.Last_Index (K)
       and then A.First = K.Cfg.First
       and then A.End_Off = K.Seg_End
       and then A.Version = Inp.P.Current,
     Post =>
       Valid_Ctx (C, Inp, Empty_Table)
       and then C.Stopped = C'Old.Stopped
       and then C.Known = C'Old.Known
       and then C.Seg_Gen = A.Gen
       and then C.Seg_Index = A.Index
       and then C.Seg_First = A.First
       and then C.Seg_End = A.End_Off
       and then C.Seg_Ver = Inp.P.Current
       and then C.Hdr_Durable
       and then C.Name_Durable
       and then (if K.Cfg.Replace
                 then C.Seg_Gen = C'Old.Seg_Gen and then C.Seg_Index = C'Old.Seg_Index
                 else C.Seg_Gen > C'Old.Seg_Gen);

   --  The outcome of the instruction that is waiting: the next instruction.
   procedure Next (C : in out Context; Inp : Inputs; Tab : Dir_Table; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => C.Phase /= Ph_Idle and then Valid_Ctx (C, Inp, Tab) and then Outcome_Ok (C.Phase, O),
     Post => Step_Post (C'Old, C, Inp, Tab, O, Ins);
end Core.Write_Order;
