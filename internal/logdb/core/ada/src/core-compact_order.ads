with Core.Failures;
with Core.Write_Model;

--  The write order of a compaction (compact.go, segment.go replaceSegment, commit.go writeObjectFile) as a step
--  protocol, with a context of its own: the writer's context (Core.Write_Order) is never shared with it. Go decides
--  what is written: the objects that are kept, the base records, the checkpoint. It tells the core each item when the
--  core asks for it (an instruction K_Want; Go answers with Offer), and the core orders the I/O of the item. Go keeps
--  the names, the salts and the bytes (docs 3.5, 3.6).
--
--  What the steps prove (each is a postcondition of every step, in Compact_Post; Begin_Compact carries its own):
--    Instr_Of:    the instruction that a step returns is the one that the phase it enters waits for: its kind, its
--                 file (the object, the directory, the segment and its identity), its offset and its length.
--    Rule_Order:  each step of a file comes only after the one before it, with its OK: a file is written before it is
--                 synced, synced before it is closed and renamed; the segments are made, synced and named in order.
--    Rule_5a:     a rename comes only when the file was synced with OK after its last write (Work_Synced).
--    Rule_5c:     a base frame goes in a segment of the new generation whose header and name are durable (Hdr_Durable,
--                 Name_Durable: set only by the OK syncs of the segment and of log/); the next segment is made only
--                 after the OK sync of the current one (Seg_Synced).
--    Rule_Files:  the new generation is made only after the files of the objects and all the directories that Go has
--                 looked at are done: a directory is synced only when it is the next one that was looked at (the
--                 ascending order, once each), and the new generation is made only when none is left.
--    Rule_Commit: the commit point is the sync of the base-end: the writer goes on in the new generation (Switch),
--                 and the state is published, only after the OK sync that follows the base-end frame (End_Written,
--                 Seg_Synced); a checkpoint is asked only after Switch.
--    Rule_Old:    a segment of the old generation is removed only after Switch and the OK outcome of the checkpoint;
--                 a segment of another generation only before the new generation is made.
--    Rule_6:      Stopped never turns False; a failed stopping instruction sets it; while it is set the instruction is
--                 a close or the end Stop, never a write, a checkpoint or Done.
--    Rule_Dirs:   the set of the directories that Go looked at only grows, and only where Go offers a file; the last
--                 that was synced changes only by the OK sync of the directory under sync (Rule_Files' other half).
--    Rule_Settled: the segment that the writer goes on in has its header and name durable and the writer is switched to
--                 it (Settled, which Core.Write_Order.Adopt_Compacted needs): it stays so, with the same segment, in
--                 whatever way the compaction ends afterwards.
--  That Go does what the instructions say, and what the outcomes mean (a sync that returned OK makes the file durable;
--  a failed sync makes nothing durable), is not proved: it is the model of the file system (docs 3.5, 3.6). So are
--  the items that Go computes, and that the directories that Go offers (Of_Object) are those of the files it has
--  looked at.
package Core.Compact_Order with SPARK_Mode, Pure is
   use Core.Write_Model;

   subtype I64 is Failures.I64;

   Header_Len    : constant := 64;      --  the header of a segment
   Max_Frame_Len : constant := 2**32;   --  far above a frame (the bound of a record body is 2**28)
   Max_Seg_Index : constant := 2**62;
   Max_Count     : constant := 2**60;   --  the bound of the counts of files

   --  What Go passes at the start: the generation that is compacted, the first sequence number of every new segment
   --  (the old state's), the limit of a segment, the number of segments of other generations to remove, whether to
   --  write again the files of the objects of the previous version, and, for the replacement of the empty segment Seg
   --  of the generation Old_Gen (a store of seq 0), Replace.
   type Compact_In is record
      Old_Gen : U64;
      First   : U64;
      Limit   : I64;
      N_Other  : U64;
      Files   : Boolean;
      Replace : Boolean;
      Seg     : U64;
   end record;

   Null_In : constant Compact_In :=
     (Old_Gen => 1, First => 0, Limit => 0, N_Other => 0, Files => False, Replace => False, Seg => 0);

   function In_Ok (X : Compact_In) return Boolean
   is (X.Old_Gen >= 1
       and then X.Old_Gen < Max_Seg_Index
       and then X.N_Other <= Max_Count
       and then (if X.Replace
                 then X.Seg >= 1 and then X.Seg <= Max_Seg_Index and then X.N_Other = 0 and then not X.Files
                 else X.Seg = 0));

   --  Each phase is the instruction that is waiting for its outcome, or the item that Go is to offer (Ph_Wt_*).
   type Compact_Phase is
     (Ph_Idle,
      --  the segments of other generations
      Ph_Rm_Remove,
      Ph_Rm_Sync_Log,
      --  the files of the objects
      Ph_Wt_Object,
      Ph_Ob_Create,
      Ph_Ob_Write,
      Ph_Ob_Sync,
      Ph_Ob_Close,
      Ph_Ob_Rename,
      Ph_Wt_Dir,
      Ph_Dr_Sync,
      --  a segment of the new generation
      Ph_G_Create,
      Ph_G_Write,
      Ph_G_Sync,
      Ph_G_Sync_Log,
      --  the base
      Ph_Wt_Frame,
      Ph_Ro_Sync,
      Ph_Fr_Write,
      Ph_Bs_Sync,
      Ph_Pt_Base,
      Ph_Wt_End,
      Ph_En_Sync,
      Ph_Pt_End,
      --  the new generation takes over
      Ph_F_Switch,
      Ph_F_Publish,
      Ph_F_Ckpt,
      Ph_F_Point_Ckpt,
      Ph_F_Head,
      --  the old generation
      Ph_Wt_Old,
      Ph_Ol_Point,
      Ph_Ol_Remove,
      Ph_Ol_Sync_Log,
      --  the replacement of the empty segment
      Ph_P_Create,
      Ph_P_Write,
      Ph_P_Sync,
      Ph_P_Rename,
      Ph_P_Switch,
      Ph_P_Sync_Log,
      Ph_P_Sync_Root,
      --  the cleanup of a file that failed, and of the segments of the new generation that stay open
      Ph_Cl_Close,
      Ph_Cl_Remove,
      Ph_Ab_Close);

   function Is_Want (Ph : Compact_Phase) return Boolean
   is (Ph in Ph_Wt_Object | Ph_Wt_Dir | Ph_Wt_Frame | Ph_Wt_End | Ph_Wt_Old);

   --  What a K_Want asks for (its Index).
   Want_Object : constant := 0;   --  Of_Object (a file that Go has looked at), or Of_Objects_End
   Want_Dir    : constant := 1;   --  Of_Dir (a directory that it has looked at, in ascending order)
   Want_Frame  : constant := 2;   --  Of_Frame (the length of the next base frame), or Of_Base_Done
   Want_End    : constant := 3;   --  Of_End_Frame (the length of the base-end frame)
   Want_Old    : constant := 4;   --  Of_Old (the number of segments of the old generation)

   --  Of_Abort is an error of Go's own (a file that cannot be read, a base record that is too large, the end of the
   --  context): the compaction fails, after it has closed what it has made.
   type Offer_Kind is
     (Of_Object, Of_Objects_End, Of_Dir, Of_Frame, Of_Base_Done, Of_End_Frame, Of_Old, Of_Abort);

   --  Dir is the directory of objects/ of the file (Of_Object, Of_Dir); Rewrite says that the file is written again;
   --  Len is the length of the frame, or the number of segments.
   type Offer_Item is record
      Kind    : Offer_Kind;
      Dir     : Byte;
      Rewrite : Boolean;
      Len     : Offset;
   end record;

   --  What the context keeps: scalars only.
   type Compact_Context is record
      Phase        : Compact_Phase := Ph_Idle;
      Cfg          : Compact_In := Null_In;
      Stopped      : Boolean := False;   --  a stopping instruction failed
      Failed       : Boolean := False;   --  an instruction whose outcome counts failed, or Go offered an abort
      Rm_I         : U64 := 0;           --  the segments of other generations that were removed
      Obj_N        : U64 := 0;           --  the files of objects that were written again (the one under work)
      Last_Dir     : Integer range -1 .. 255 := -1;   --  the directory of the last file that Go looked at
      Dirs_Set     : Dir_Set := No_Dirs;              --  the directories that Go has looked at
      Last_Done    : Integer range -1 .. 255 := -1;   --  the last one that was synced: all of them up to it were
      Cur_Dir      : Byte := 0;
      Work         : Role_Kind := R_None;             --  the file under work: an object's or a segment's
      Work_Synced  : Boolean := False;   --  it was synced with OK, and nothing was written since
      Clean_Remove : Boolean := False;   --  the cleanup removes it after the close
      Seg_N        : U64 := 0;           --  the segments of the new generation that have their header
      Seg_End      : Offset := 0;        --  where the last one ends
      Seg_Synced   : Boolean := False;   --  it was synced with OK, and nothing was written since
      Hdr_Durable  : Boolean := False;
      Name_Durable : Boolean := False;
      Frame_Len    : Offset := 0;        --  the frame that waits for its write
      Is_End       : Boolean := False;   --  it is the base-end
      End_Written  : Boolean := False;
      Switched     : Boolean := False;   --  the writer goes on in the last segment
      Ckpt_Ok      : Boolean := False;   --  the checkpoint of the new generation returned OK
      Old_N        : U64 := 0;
      Old_I        : U64 := 0;
      Ab_I         : U64 := 0;
   end record;

   --  The directories that Go has looked at, in ascending order: the last is Last. The next one after After is B.
   function Seen_Ok (S : Dir_Set; Last : Integer) return Boolean
   is ((for all B in Byte => (if S (B) then Integer (B) <= Last))
       and then (if Last in 0 .. 255 then S (Byte (Last))));

   function Is_Next (S : Dir_Set; After : Integer; B : Byte) return Boolean
   is (S (B)
       and then Integer (B) > After
       and then (for all D in Byte => (if S (D) and then Integer (D) > After then D >= B)));

   --  The writer goes on in a segment whose header and name are durable.
   function Settled (C : Compact_Context) return Boolean
   is (C.Switched and then C.Hdr_Durable and then C.Name_Durable);

   --  Core.Write_Order.Adopt_Compacted may take the segment: the compaction has ended, after the switch.
   function Adoptable (C : Compact_Context) return Boolean
   is (C.Phase = Ph_Idle and then Settled (C));

   --  The segment that the writer goes on in.
   function Last_Gen (C : Compact_Context) return U64
   is (if C.Cfg.Replace then C.Cfg.Old_Gen else C.Cfg.Old_Gen + 1);

   function Last_Index (C : Compact_Context) return U64
   is (if C.Cfg.Replace then C.Cfg.Seg else C.Seg_N);

   --  The instructions, as the steps build them and as the phases wait for them (Instr_Of).

   function Term (K : Instr_Kind) return Instr
   is (Instr'(Kind => K, others => <>));

   function Plain (K : Instr_Kind; R : Role_Kind) return Instr
   is (Instr'(Kind => K, Role => R, others => <>));

   function Want_Ins (Code : U64) return Instr
   is (Instr'(Kind => K_Want, Index => Code, others => <>));

   function Point_Ins (P : Point_Kind; Ignore : Boolean) return Instr
   is (Instr'(Kind => K_Point, Point => P, Ignore => Ignore, others => <>));

   --  The head write that Go does not look at the outcome of, and counts if it fails.
   function Head_Ins return Instr
   is (Instr'(Kind => K_Head_Write, Role => R_Head, Ignore => True, Count => True, others => <>));

   function Obj_Ins (K : Instr_Kind; I : U64) return Instr
   is (Instr'(Kind => K, Role => R_Obj_Temp, Index => I, others => <>));

   --  The I-th segment of another generation, or of the old one, which is removed, the last first.
   function Idx_Ins (K : Instr_Kind; R : Role_Kind; I : U64) return Instr
   is (Instr'(Kind => K, Role => R, Index => I, others => <>));

   function Dir_Ins (D : Byte) return Instr
   is (Instr'(Kind => K_Sync_Dir, Role => R_Obj_Dir, Index => U64 (D), others => <>));

   --  The segment Seg of the new generation.
   function Gen_Ins (C : Compact_Context; K : Instr_Kind; Seg : U64) return Instr
   is (Instr'(Kind => K, Role => R_Gen_Seg, Gen => C.Cfg.Old_Gen + 1, Seg => Seg, First => C.Cfg.First, others => <>));

   --  The temporary file of the replacement of the segment Seg of the old generation.
   function Temp_Ins (C : Compact_Context; K : Instr_Kind) return Instr
   is (Instr'
         (Kind   => K,
          Role   => R_Seg_Temp,
          Gen    => C.Cfg.Old_Gen,
          Seg    => C.Cfg.Seg,
          First  => C.Cfg.First,
          others => <>));

   function Header_Ins (C : Compact_Context; Temp : Boolean) return Instr
   is (if Temp
       then Instr'(Temp_Ins (C, K_Write) with delta What => W_Seg_Header, Size => Header_Len)
       else Instr'(Gen_Ins (C, K_Write, C.Seg_N + 1) with delta What => W_Seg_Header, Size => Header_Len));

   --  The frame goes after the last record of the last segment.
   function Frame_Ins (C : Compact_Context) return Instr
   is (Instr'(Gen_Ins (C, K_Write, C.Seg_N) with delta What => W_Base_Frame, Off => C.Seg_End, Size => C.Frame_Len));

   --  An instruction on the file under work that Go does not look at the outcome of.
   function Work_Ins (C : Compact_Context; K : Instr_Kind) return Instr
   is (case C.Work is
         when R_Obj_Temp => Instr'(Obj_Ins (K, C.Obj_N) with delta Ignore => True),
         when R_Gen_Seg  => Instr'(Gen_Ins (C, K, C.Seg_N + 1) with delta Ignore => True),
         when R_Seg_Temp => Instr'(Temp_Ins (C, K) with delta Ignore => True),
         when others     => Term (K));

   function Is_Frame_Ins (Ins : Instr) return Boolean
   is (Ins.Kind = K_Write and then Ins.What = W_Base_Frame);

   --  The numbers that every phase has in bounds.
   function Base_Ok (C : Compact_Context) return Boolean
   is (In_Ok (C.Cfg)
       and then (if C.Stopped then C.Failed)
       and then C.Rm_I <= C.Cfg.N_Other
       and then C.Obj_N <= Max_Count
       and then Seen_Ok (C.Dirs_Set, C.Last_Dir)
       and then C.Last_Done <= C.Last_Dir
       and then (if C.Last_Done >= 0 then C.Dirs_Set (Byte (C.Last_Done)))
       and then C.Seg_N <= Max_Seg_Index
       and then C.Seg_End <= Max_Len
       and then C.Frame_Len <= Max_Frame_Len
       and then C.Old_N <= Max_Count
       and then C.Old_I <= C.Old_N
       and then C.Ab_I <= C.Seg_N
       and then (if C.End_Written then C.Is_End)
       and then (if C.Is_End and then not C.End_Written then C.Frame_Len >= 1)
       and then (if C.Switched then C.Seg_End >= Header_Len and then (C.Cfg.Replace or else C.Seg_N >= 1)));

   --  Nothing of the new generation exists yet, and the compaction runs.
   function Early (C : Compact_Context) return Boolean
   is (not C.Failed
       and then C.Seg_N = 0
       and then C.Seg_End = 0
       and then not C.Seg_Synced
       and then not C.Hdr_Durable
       and then not C.Name_Durable
       and then C.Frame_Len = 0
       and then not C.Is_End
       and then not C.End_Written
       and then not C.Switched
       and then not C.Ckpt_Ok
       and then C.Old_N = 0
       and then C.Old_I = 0
       and then C.Ab_I = 0);

   --  No file of an object was looked at, and no file is under work.
   function No_Objects (C : Compact_Context) return Boolean
   is (C.Obj_N = 0
       and then C.Last_Dir = -1
       and then C.Last_Done = -1
       and then C.Work = R_None
       and then not C.Work_Synced
       and then not C.Clean_Remove);

   --  The new generation has segments, and the base is being written: not yet the commit point.
   function Running (C : Compact_Context) return Boolean
   is (not C.Failed
       and then not C.Cfg.Replace
       and then C.Seg_N >= 1
       and then C.Seg_End >= Header_Len
       and then not C.Switched
       and then not C.Ckpt_Ok
       and then C.Old_N = 0
       and then C.Old_I = 0
       and then C.Ab_I = 0
       and then C.Work = R_None
       and then not C.Clean_Remove
       and then C.Rm_I = C.Cfg.N_Other
       and then C.Last_Done = C.Last_Dir);

   --  The writer has gone on in the new generation, and is not done with the old one.
   function Taken (C : Compact_Context) return Boolean
   is (not C.Cfg.Replace
       and then C.Seg_N >= 1
       and then C.Seg_End >= Header_Len
       and then C.Switched
       and then C.Hdr_Durable
       and then C.Name_Durable
       and then C.Seg_Synced
       and then C.End_Written
       and then C.Is_End
       and then C.Frame_Len = 0
       and then C.Ab_I = 0
       and then C.Work = R_None
       and then not C.Clean_Remove);

   --  The file under work is of a kind that the cleanup knows, and its index is in bounds.
   function Work_Ok (C : Compact_Context) return Boolean
   is (case C.Work is
         when R_Obj_Temp => C.Cfg.Files and then C.Obj_N < Max_Count,
         when R_Gen_Seg  => not C.Cfg.Replace and then C.Seg_N < Max_Seg_Index,
         when R_Seg_Temp => C.Cfg.Replace,
         when others     => False);

   function Phase_Ok (C : Compact_Context) return Boolean
   is (case C.Phase is
         when Ph_Idle         => True,
         when Ph_Rm_Remove    =>
           Early (C)
           and then not C.Cfg.Replace
           and then C.Rm_I < C.Cfg.N_Other
           and then No_Objects (C),
         when Ph_Rm_Sync_Log  =>
           Early (C)
           and then not C.Cfg.Replace
           and then C.Rm_I >= 1
           and then C.Rm_I <= C.Cfg.N_Other
           and then No_Objects (C),
         when Ph_Wt_Object    =>
           Early (C)
           and then C.Cfg.Files
           and then C.Rm_I = C.Cfg.N_Other
           and then C.Obj_N <= Max_Count
           and then C.Work = R_None
           and then not C.Work_Synced
           and then not C.Clean_Remove
           and then C.Last_Done = -1,
         when Ph_Ob_Create | Ph_Ob_Write | Ph_Ob_Sync =>
           Early (C)
           and then C.Cfg.Files
           and then C.Rm_I = C.Cfg.N_Other
           and then C.Obj_N < Max_Count
           and then C.Work = R_Obj_Temp
           and then not C.Work_Synced
           and then not C.Clean_Remove
           and then C.Last_Done = -1,
         when Ph_Ob_Close | Ph_Ob_Rename =>
           Early (C)
           and then C.Cfg.Files
           and then C.Rm_I = C.Cfg.N_Other
           and then C.Obj_N < Max_Count
           and then C.Work = R_Obj_Temp
           and then C.Work_Synced
           and then not C.Clean_Remove
           and then C.Last_Done = -1,
         when Ph_Wt_Dir | Ph_Dr_Sync =>
           Early (C)
           and then C.Cfg.Files
           and then C.Rm_I = C.Cfg.N_Other
           and then C.Work = R_None
           and then not C.Work_Synced
           and then not C.Clean_Remove
           and then C.Last_Done < C.Last_Dir
           and then (if C.Phase = Ph_Dr_Sync then Is_Next (C.Dirs_Set, C.Last_Done, C.Cur_Dir)),
         when Ph_G_Create | Ph_G_Write =>
           not C.Failed
           and then not C.Cfg.Replace
           and then C.Work = R_Gen_Seg
           and then not C.Work_Synced
           and then not C.Clean_Remove
           and then C.Seg_N < Max_Seg_Index
           and then C.Rm_I = C.Cfg.N_Other
           and then C.Last_Done = C.Last_Dir
           and then (if C.Seg_N = 0
                     then Early (C)
                     else
                       C.Seg_End >= Header_Len
                       and then C.Seg_Synced
                       and then C.Hdr_Durable
                       and then C.Name_Durable
                       and then C.Frame_Len >= 1
                       and then not C.End_Written
                       and then not C.Switched
                       and then not C.Ckpt_Ok
                       and then C.Old_N = 0
                       and then C.Old_I = 0
                       and then C.Ab_I = 0),
         when Ph_G_Sync       =>
           Running (C)
           and then C.Seg_End = Header_Len
           and then not C.Seg_Synced
           and then not C.Hdr_Durable
           and then not C.Name_Durable
           and then not C.End_Written,
         when Ph_G_Sync_Log   =>
           Running (C)
           and then C.Seg_End = Header_Len
           and then C.Seg_Synced
           and then C.Hdr_Durable
           and then not C.Name_Durable
           and then not C.End_Written,
         when Ph_Wt_Frame     =>
           Running (C)
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then C.Frame_Len = 0
           and then not C.Is_End
           and then not C.End_Written,
         when Ph_Ro_Sync      =>
           Running (C)
           and then C.Seg_N < Max_Seg_Index
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then C.Frame_Len >= 1
           and then not C.End_Written,
         when Ph_Fr_Write     =>
           Running (C)
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then not C.Seg_Synced
           and then C.Frame_Len >= 1
           and then C.Seg_End <= Max_Len - C.Frame_Len
           and then not C.End_Written,
         when Ph_Bs_Sync      =>
           Running (C)
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then C.Frame_Len = 0
           and then not C.Is_End
           and then not C.End_Written,
         when Ph_Pt_Base | Ph_Wt_End =>
           Running (C)
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then C.Seg_Synced
           and then C.Frame_Len = 0
           and then not C.Is_End
           and then not C.End_Written,
         when Ph_En_Sync      =>
           Running (C)
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then not C.Seg_Synced
           and then C.Frame_Len = 0
           and then C.Is_End
           and then C.End_Written,
         when Ph_Pt_End | Ph_F_Switch =>
           Running (C)
           and then C.Hdr_Durable
           and then C.Name_Durable
           and then C.Seg_Synced
           and then C.Frame_Len = 0
           and then C.Is_End
           and then C.End_Written,
         when Ph_F_Publish | Ph_F_Ckpt =>
           not C.Failed and then Taken (C) and then not C.Ckpt_Ok and then C.Old_N = 0 and then C.Old_I = 0,
         when Ph_F_Point_Ckpt =>
           not C.Failed and then Taken (C) and then C.Ckpt_Ok and then C.Old_N = 0 and then C.Old_I = 0,
         when Ph_F_Head       =>
           Taken (C)
           and then C.Ckpt_Ok = (not C.Failed)
           and then not C.Stopped
           and then C.Old_N = 0
           and then C.Old_I = 0,
         when Ph_Wt_Old       =>
           not C.Failed and then Taken (C) and then C.Ckpt_Ok and then C.Old_N = 0 and then C.Old_I = 0,
         when Ph_Ol_Point | Ph_Ol_Remove =>
           not C.Failed and then Taken (C) and then C.Ckpt_Ok and then C.Old_I < C.Old_N,
         when Ph_Ol_Sync_Log  =>
           not C.Failed and then Taken (C) and then C.Ckpt_Ok and then C.Old_I = C.Old_N,
         when Ph_P_Create | Ph_P_Write | Ph_P_Sync =>
           Early (C)
           and then C.Cfg.Replace
           and then C.Work = R_Seg_Temp
           and then not C.Work_Synced
           and then not C.Clean_Remove,
         when Ph_P_Rename     =>
           Early (C)
           and then C.Cfg.Replace
           and then C.Work = R_Seg_Temp
           and then C.Work_Synced
           and then not C.Clean_Remove,
         when Ph_P_Switch     =>
           Early (C)
           and then C.Cfg.Replace
           and then C.Work = R_None
           and then C.Work_Synced
           and then not C.Clean_Remove,
         when Ph_P_Sync_Log | Ph_P_Sync_Root =>
           not C.Failed
           and then C.Cfg.Replace
           and then C.Seg_N = 0
           and then C.Seg_End = Header_Len
           and then C.Switched
           and then C.Hdr_Durable
           and then not C.Name_Durable
           and then not C.Seg_Synced
           and then C.Frame_Len = 0
           and then not C.Is_End
           and then not C.End_Written
           and then not C.Ckpt_Ok
           and then C.Old_N = 0
           and then C.Old_I = 0
           and then C.Ab_I = 0
           and then C.Work = R_None
           and then not C.Work_Synced
           and then not C.Clean_Remove,
         when Ph_Cl_Close     =>
           C.Failed
           and then Work_Ok (C)
           and then C.Clean_Remove /= C.Stopped
           and then not C.Switched
           and then not C.Ckpt_Ok
           and then C.Ab_I = 0
           and then C.Old_N = 0
           and then C.Old_I = 0
           and then not C.End_Written,
         when Ph_Cl_Remove    =>
           C.Failed
           and then not C.Stopped
           and then Work_Ok (C)
           and then not C.Clean_Remove
           and then not C.Switched
           and then not C.Ckpt_Ok
           and then C.Ab_I = 0
           and then C.Old_N = 0
           and then C.Old_I = 0
           and then not C.End_Written,
         when Ph_Ab_Close     =>
           C.Failed
           and then C.Work = R_None
           and then not C.Clean_Remove
           and then not C.Switched
           and then not C.Ckpt_Ok
           and then C.Old_N = 0
           and then C.Old_I = 0
           and then C.Ab_I >= 1
           and then C.Ab_I <= C.Seg_N);

   function Valid_Compact (C : Compact_Context) return Boolean
   is (Base_Ok (C) and then Phase_Ok (C));

   --  What the outcome of the instruction that is waiting can be: a point is Ok or Aborted, a marker Ok, the rest Ok
   --  or Failed. A phase that waits for an item has no outcome.
   function Outcome_Ok (Ph : Compact_Phase; O : Outcome_Kind) return Boolean
   is (case Ph is
         when Ph_Idle | Ph_Wt_Object | Ph_Wt_Dir | Ph_Wt_Frame | Ph_Wt_End | Ph_Wt_Old => False,
         when Ph_Pt_Base | Ph_Pt_End | Ph_F_Point_Ckpt | Ph_Ol_Point                       => O /= O_Failed,
         when Ph_F_Switch | Ph_F_Publish | Ph_P_Switch                                     => O = O_Ok,
         when others                                                                       => O /= O_Aborted);

   --  What an offer can be, in the phase that waits for it.
   function Offer_Ok (C : Compact_Context; X : Offer_Item) return Boolean
   is (case C.Phase is
         when Ph_Wt_Object =>
           (case X.Kind is
              when Of_Object                 =>
                Integer (X.Dir) >= C.Last_Dir and then (if X.Rewrite then C.Obj_N < Max_Count),
              when Of_Objects_End | Of_Abort => True,
              when others                    => False),
         when Ph_Wt_Dir    => X.Kind = Of_Dir and then Is_Next (C.Dirs_Set, C.Last_Done, X.Dir),
         when Ph_Wt_Frame  =>
           (case X.Kind is
              when Of_Frame                 =>
                X.Len >= 1
                and then X.Len <= Max_Frame_Len
                and then C.Seg_End <= Max_Len - X.Len
                and then C.Seg_N < Max_Seg_Index,
              when Of_Base_Done | Of_Abort => True,
              when others                  => False),
         when Ph_Wt_End    =>
           X.Kind = Of_End_Frame
           and then X.Len >= 1
           and then X.Len <= Max_Frame_Len
           and then C.Seg_End <= Max_Len - X.Len
           and then C.Seg_N < Max_Seg_Index,
         when Ph_Wt_Old    =>
           (case X.Kind is
              when Of_Old   => X.Len <= Max_Count,
              when Of_Abort => True,
              when others   => False),
         when others       => False);

   --  The instruction that each phase waits for: the one that the step which enters the phase returns, in the context
   --  that it leaves.
   function Instr_Of (C : Compact_Context) return Instr
   is (case C.Phase is
         when Ph_Idle                                        =>
           Null_Instr,
         when Ph_Rm_Remove                                   =>
           Idx_Ins (K_Remove, R_Other_Seg, C.Rm_I),
         when Ph_Rm_Sync_Log | Ph_G_Sync_Log | Ph_Ol_Sync_Log | Ph_P_Sync_Log =>
           Plain (K_Sync_Dir, R_Log),
         when Ph_Wt_Object                                   =>
           Want_Ins (Want_Object),
         when Ph_Wt_Dir                                      =>
           Want_Ins (Want_Dir),
         when Ph_Wt_Frame                                    =>
           Want_Ins (Want_Frame),
         when Ph_Wt_End                                      =>
           Want_Ins (Want_End),
         when Ph_Wt_Old                                      =>
           Want_Ins (Want_Old),
         when Ph_Ob_Create                                   =>
           Obj_Ins (K_Create, C.Obj_N),
         when Ph_Ob_Write                                    =>
           Instr'(Obj_Ins (K_Write, C.Obj_N) with delta What => W_Obj_Data),
         when Ph_Ob_Sync                                     =>
           Obj_Ins (K_Sync, C.Obj_N),
         when Ph_Ob_Close                                    =>
           Obj_Ins (K_Close, C.Obj_N),
         when Ph_Ob_Rename                                   =>
           Obj_Ins (K_Rename, C.Obj_N),
         when Ph_Dr_Sync                                     =>
           Dir_Ins (C.Cur_Dir),
         when Ph_G_Create                                    =>
           Gen_Ins (C, K_Create, C.Seg_N + 1),
         when Ph_G_Write                                     =>
           Header_Ins (C, False),
         when Ph_G_Sync | Ph_Ro_Sync | Ph_Bs_Sync | Ph_En_Sync =>
           Gen_Ins (C, K_Sync, C.Seg_N),
         when Ph_Fr_Write                                    =>
           Frame_Ins (C),
         when Ph_Pt_Base                                     =>
           Point_Ins (P_Compact_Base, False),
         when Ph_Pt_End                                      =>
           Point_Ins (P_Compact_Base_End, True),
         when Ph_F_Switch                                    =>
           Gen_Ins (C, K_Switch, C.Seg_N),
         when Ph_F_Publish                                   =>
           Term (K_Publish),
         when Ph_F_Ckpt                                      =>
           Term (K_Checkpoint),
         when Ph_F_Point_Ckpt                                =>
           Point_Ins (P_Compact_Checkpoint, True),
         when Ph_F_Head                                      =>
           Head_Ins,
         when Ph_Ol_Point                                    =>
           Point_Ins (P_Compact_Delete, True),
         when Ph_Ol_Remove                                   =>
           Idx_Ins (K_Remove, R_Old_Seg, C.Old_I),
         when Ph_P_Create                                    =>
           Temp_Ins (C, K_Create),
         when Ph_P_Write                                     =>
           Header_Ins (C, True),
         when Ph_P_Sync                                      =>
           Temp_Ins (C, K_Sync),
         when Ph_P_Rename                                    =>
           Temp_Ins (C, K_Rename),
         when Ph_P_Switch                                    =>
           Temp_Ins (C, K_Switch),
         when Ph_P_Sync_Root                                 =>
           Plain (K_Sync_Dir, R_Root),
         when Ph_Cl_Close                                    =>
           Work_Ins (C, K_Close),
         when Ph_Cl_Remove                                   =>
           Work_Ins (C, K_Remove),
         when Ph_Ab_Close                                    =>
           Instr'(Gen_Ins (C, K_Close, C.Ab_I) with delta Ignore => True));

   --  The instructions that stop the engine when they fail (docs 3.5): the syncs, and the base-end's write.
   function Stops (C : Compact_Context) return Boolean
   is (C.Phase
       in Ph_Rm_Sync_Log
        | Ph_Dr_Sync
        | Ph_Ob_Sync
        | Ph_G_Sync
        | Ph_G_Sync_Log
        | Ph_Ro_Sync
        | Ph_Bs_Sync
        | Ph_En_Sync
        | Ph_Ol_Sync_Log
        | Ph_P_Sync
        | Ph_P_Sync_Log
        | Ph_P_Sync_Root
       or else (C.Phase = Ph_Fr_Write and then C.Is_End));

   --  Rule 6: after a stopping instruction failed, nothing but the closes of the files comes, and the end is Stop.
   function Rule_6 (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Old.Stopped then Nw.Stopped)
       and then (if Stops (Old) and then O = O_Failed then Nw.Stopped)
       and then (if Nw.Stopped and then not Old.Stopped then O = O_Failed and then Stops (Old))
       and then (if Nw.Stopped then Ins.Kind in K_Close | K_Stop)
       and then (if Ins.Kind = K_Stop then Nw.Stopped)
       and then not (Nw.Stopped and then Is_Write (Ins.Kind)));

   --  Rule 5 (a): the temporary file is renamed only after it was synced, with nothing written since.
   function Rule_5a (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Rename then Nw.Work_Synced and then Ins.Role in R_Obj_Temp | R_Seg_Temp)
       and then (if Ins.Kind in K_Create | K_Write and then not Is_Frame_Ins (Ins) then not Nw.Work_Synced)
       and then (if Nw.Work_Synced and then not Old.Work_Synced
                 then O = O_Ok and then Old.Phase in Ph_Ob_Sync | Ph_P_Sync));

   --  Rule 5 (c): a base frame is written only in a segment whose header and name are durable; the next segment is
   --  made only after the OK sync of the current one.
   function Rule_5c (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Is_Frame_Ins (Ins)
        then
          Nw.Hdr_Durable
          and then Nw.Name_Durable
          and then Ins.Role = R_Gen_Seg
          and then Ins.Seg = Nw.Seg_N
          and then Nw.Seg_N >= 1
          and then not Nw.Switched)
       and then (if Nw.Hdr_Durable and then not Old.Hdr_Durable
                 then O = O_Ok and then Old.Phase in Ph_G_Sync | Ph_P_Switch)
       and then (if Nw.Name_Durable and then not Old.Name_Durable
                 then O = O_Ok and then Old.Phase in Ph_G_Sync_Log | Ph_P_Sync_Root)
       and then (if Ins.Kind = K_Create and then Ins.Role = R_Gen_Seg and then Ins.Seg >= 2
                 then O = O_Ok and then Old.Phase = Ph_Ro_Sync and then Nw.Seg_Synced));

   --  The new generation is made only after the files of the objects and their directories are done.
   function Rule_Files (Nw : Compact_Context; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Create and then Ins.Role = R_Gen_Seg
        then Nw.Last_Done = Nw.Last_Dir and then Nw.Rm_I = Nw.Cfg.N_Other)
       and then (if Ins.Kind = K_Create and then Ins.Role = R_Obj_Temp
                 then Nw.Cfg.Files and then Nw.Rm_I = Nw.Cfg.N_Other)
       and then (if Ins.Kind = K_Sync_Dir and then Ins.Role = R_Obj_Dir
                 then
          Nw.Cfg.Files
          and then Nw.Last_Done < Nw.Last_Dir
          and then Ins.Index <= 255
          and then Is_Next (Nw.Dirs_Set, Nw.Last_Done, Byte (Ins.Index))));

   --  The commit point: the writer goes on in the new generation, and the state is published, only after the OK sync
   --  that follows the base-end; a checkpoint is asked only after the switch.
   function Rule_Commit (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind in K_Switch | K_Publish and then not Nw.Cfg.Replace
        then
          Nw.End_Written
          and then Nw.Seg_Synced
          and then Nw.Hdr_Durable
          and then Nw.Name_Durable
          and then Nw.Is_End)
       and then (if Ins.Kind = K_Switch and then Nw.Cfg.Replace then Nw.Work_Synced and then Ins.Role = R_Seg_Temp)
       and then (if Ins.Kind = K_Switch and then not Nw.Cfg.Replace
                 then Ins.Role = R_Gen_Seg and then Ins.Seg = Nw.Seg_N)
       and then (if Ins.Kind = K_Publish then Nw.Switched)
       and then (if Ins.Kind = K_Checkpoint then Nw.Switched and then Nw.Hdr_Durable and then Nw.Name_Durable)
       and then (if Nw.End_Written and then not Old.End_Written
                 then O = O_Ok and then Old.Phase = Ph_Fr_Write and then Old.Is_End)
       and then (if Nw.Seg_Synced and then not Old.Seg_Synced
                 then O = O_Ok and then Old.Phase in Ph_G_Sync | Ph_Ro_Sync | Ph_Bs_Sync | Ph_En_Sync)
       and then (if Is_Frame_Ins (Ins) then not Nw.Seg_Synced)
       and then (if Nw.Switched and then not Old.Switched then Old.Phase in Ph_F_Switch | Ph_P_Switch));

   --  The old generation goes only after the new one has taken over and its checkpoint has returned OK; the segments
   --  of other generations go before anything of the new one is made.
   function Rule_Old (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Remove and then Ins.Role = R_Old_Seg
        then Nw.Switched and then Nw.Ckpt_Ok and then not Nw.Stopped and then not Nw.Failed)
       and then (if Ins.Kind = K_Point and then Ins.Point = P_Compact_Delete then Nw.Ckpt_Ok)
       and then (if Ins.Kind = K_Remove and then Ins.Role = R_Other_Seg
                 then not Nw.Switched and then Nw.Seg_N = 0 and then not Nw.Failed)
       and then (if Nw.Ckpt_Ok and then not Old.Ckpt_Ok then O = O_Ok and then Old.Phase = Ph_F_Ckpt));

   --  What ends the compaction, and what an error is.
   function Rule_Ends (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Done
        then
          O = O_Ok
          and then Old.Phase in Ph_Ol_Sync_Log | Ph_P_Sync_Root
          and then not Nw.Failed
          and then not Nw.Stopped)
       and then (if Ins.Kind = K_Fail then Nw.Failed and then not Nw.Stopped)
       and then (if Nw.Failed and then not Old.Failed then O /= O_Ok or else Is_Want (Old.Phase))
       and then (if Old.Failed then Nw.Failed));

   --  The segment that the writer goes on in, and where it ends, change only where a segment is made or a frame is
   --  written; once the writer has gone on in it, it stays, and so do its flags, however the compaction ends.
   function Seg_Kept (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind) return Boolean
   is ((if Nw.Seg_N /= Old.Seg_N
        then
          Nw.Seg_N = Old.Seg_N + 1
          and then Old.Phase = Ph_G_Write
          and then O = O_Ok
          and then Nw.Seg_End = Header_Len)
       and then (if Nw.Seg_End /= Old.Seg_End
                 then
                   (Old.Phase in Ph_G_Write | Ph_P_Switch and then Nw.Seg_End = Header_Len)
                   or else (Old.Phase = Ph_Fr_Write
                            and then O = O_Ok
                            and then Nw.Seg_End - Old.Seg_End = Old.Frame_Len))
       and then (if Old.Switched
                 then
                   Nw.Switched
                   and then Nw.Seg_N = Old.Seg_N
                   and then Nw.Seg_End = Old.Seg_End
                   and then (if Old.Hdr_Durable then Nw.Hdr_Durable)
                   and then (if Old.Name_Durable then Nw.Name_Durable)));

   --  The writer is settled in a segment (its header and name are durable) only by the OK of the switch, or of the sync
   --  of the engine's directory of a replacement; once it is, it stays.
   function Rule_Settled (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind) return Boolean
   is ((if Settled (Nw) and then not Settled (Old)
        then O = O_Ok and then Old.Phase in Ph_F_Switch | Ph_P_Sync_Root)
       and then (if Settled (Old) then Settled (Nw)));

   --  The directories: the set that Go has looked at, and its last, change only where Go offers a file (Ph_Wt_Object),
   --  and the set only grows; the last that was synced changes only by the OK sync of the directory under sync, to it.
   --  With Rule_Files, which makes each sync the next of the set and the new generation wait until the last of the set
   --  is synced, every directory that Go looked at is synced, once, before the new generation is made.
   function Rule_Dirs (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind) return Boolean
   is ((if Nw.Last_Done /= Old.Last_Done
        then O = O_Ok and then Old.Phase = Ph_Dr_Sync and then Nw.Last_Done = Integer (Old.Cur_Dir))
       and then (if Nw.Last_Dir /= Old.Last_Dir or else Nw.Dirs_Set /= Old.Dirs_Set then Old.Phase = Ph_Wt_Object)
       and then Nw.Last_Dir >= Old.Last_Dir
       and then (for all B in Byte => (if Old.Dirs_Set (B) then Nw.Dirs_Set (B))));

   --  The order of the steps of a file and of the base: each phase comes only after the one before it, with its OK
   --  where the outcome matters.
   function Rule_Order (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind) return Boolean
   is (case Nw.Phase is
         when Ph_Rm_Remove    => Old.Phase = Ph_Rm_Sync_Log and then O = O_Ok,
         when Ph_Rm_Sync_Log  => Old.Phase = Ph_Rm_Remove and then O = O_Ok,
         when Ph_Wt_Object    => Old.Phase in Ph_Wt_Object | Ph_Rm_Sync_Log | Ph_Ob_Rename and then O = O_Ok,
         when Ph_Ob_Create    => Old.Phase = Ph_Wt_Object and then O = O_Ok,
         when Ph_Ob_Write     => Old.Phase = Ph_Ob_Create and then O = O_Ok,
         when Ph_Ob_Sync      => Old.Phase = Ph_Ob_Write and then O = O_Ok,
         when Ph_Ob_Close     => Old.Phase = Ph_Ob_Sync and then O = O_Ok,
         when Ph_Ob_Rename    => Old.Phase = Ph_Ob_Close and then O = O_Ok,
         when Ph_Wt_Dir       => Old.Phase in Ph_Wt_Object | Ph_Dr_Sync and then O = O_Ok,
         when Ph_Dr_Sync      => Old.Phase = Ph_Wt_Dir and then O = O_Ok,
         when Ph_G_Create     =>
           Old.Phase in Ph_Rm_Sync_Log | Ph_Wt_Object | Ph_Dr_Sync | Ph_Ro_Sync and then O = O_Ok,
         when Ph_G_Write      => Old.Phase = Ph_G_Create and then O = O_Ok,
         when Ph_G_Sync       => Old.Phase = Ph_G_Write and then O = O_Ok,
         when Ph_G_Sync_Log   => Old.Phase = Ph_G_Sync and then O = O_Ok,
         when Ph_Wt_Frame     => Old.Phase in Ph_G_Sync_Log | Ph_Fr_Write and then O = O_Ok,
         when Ph_Ro_Sync      => Old.Phase in Ph_Wt_Frame | Ph_Wt_End and then O = O_Ok,
         when Ph_Fr_Write     => Old.Phase in Ph_Wt_Frame | Ph_Wt_End | Ph_G_Sync_Log and then O = O_Ok,
         when Ph_Bs_Sync      => Old.Phase = Ph_Wt_Frame and then O = O_Ok,
         when Ph_Pt_Base      => Old.Phase = Ph_Bs_Sync and then O = O_Ok,
         when Ph_Wt_End       => Old.Phase = Ph_Pt_Base and then O = O_Ok,
         when Ph_En_Sync      => Old.Phase = Ph_Fr_Write and then O = O_Ok,
         when Ph_Pt_End       => Old.Phase = Ph_En_Sync and then O = O_Ok,
         when Ph_F_Switch     => Old.Phase = Ph_Pt_End,
         when Ph_F_Publish    => Old.Phase = Ph_F_Switch,
         when Ph_F_Ckpt       => Old.Phase = Ph_F_Publish,
         when Ph_F_Point_Ckpt => Old.Phase = Ph_F_Ckpt and then O = O_Ok,
         when Ph_F_Head       => Old.Phase = Ph_F_Point_Ckpt or else (Old.Phase = Ph_F_Ckpt and then O = O_Failed),
         when Ph_Wt_Old       => Old.Phase = Ph_F_Head,
         when Ph_Ol_Point     => Old.Phase in Ph_Wt_Old | Ph_Ol_Remove and then O = O_Ok,
         when Ph_Ol_Remove    => Old.Phase = Ph_Ol_Point,
         when Ph_Ol_Sync_Log  => Old.Phase in Ph_Wt_Old | Ph_Ol_Remove and then O = O_Ok,
         when Ph_P_Write      => Old.Phase = Ph_P_Create and then O = O_Ok,
         when Ph_P_Sync       => Old.Phase = Ph_P_Write and then O = O_Ok,
         when Ph_P_Rename     => Old.Phase = Ph_P_Sync and then O = O_Ok,
         when Ph_P_Switch     => Old.Phase = Ph_P_Rename and then O = O_Ok,
         when Ph_P_Sync_Log   => Old.Phase = Ph_P_Switch,
         when Ph_P_Sync_Root  => Old.Phase = Ph_P_Sync_Log and then O = O_Ok,
         when Ph_Ab_Close     => Old.Phase in Ph_Ab_Close | Ph_Cl_Close | Ph_Cl_Remove | Ph_G_Create
                                              | Ph_G_Sync | Ph_G_Sync_Log | Ph_Ro_Sync | Ph_Fr_Write | Ph_Bs_Sync
                                              | Ph_Pt_Base | Ph_En_Sync | Ph_Wt_Frame,
         when Ph_Cl_Close     =>
           Old.Phase in Ph_Ob_Write | Ph_Ob_Sync | Ph_G_Write | Ph_P_Write | Ph_P_Sync | Ph_P_Rename,
         when Ph_Cl_Remove    => Old.Phase in Ph_Cl_Close | Ph_Ob_Close | Ph_Ob_Rename,
         when others          => True);

   function Compact_Post
     (Old : Compact_Context; Nw : Compact_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is (Valid_Compact (Nw)
       and then Nw.Cfg = Old.Cfg
       and then Ins.Kind /= K_None
       and then Rule_6 (Old, Nw, O, Ins)
       and then Rule_5a (Old, Nw, O, Ins)
       and then Rule_5c (Old, Nw, O, Ins)
       and then Rule_Files (Nw, Ins)
       and then Rule_Commit (Old, Nw, O, Ins)
       and then Rule_Old (Old, Nw, O, Ins)
       and then Rule_Ends (Old, Nw, O, Ins)
       and then Rule_Settled (Old, Nw, O)
       and then Rule_Dirs (Old, Nw, O)
       and then Rule_Order (Old, Nw, O)
       and then Seg_Kept (Old, Nw, O)
       and then (if Ins.Kind in K_Done | K_Fail | K_Stop
                 then Nw.Phase = Ph_Idle and then Ins = Term (Ins.Kind)
                 else Nw.Phase /= Ph_Idle and then Ins = Instr_Of (Nw)));

   function Offer_Post (Old : Compact_Context; Nw : Compact_Context; X : Offer_Item; Ins : Instr) return Boolean
   is (Compact_Post (Old, Nw, O_Ok, Ins)
       and then (if X.Kind = Of_Abort then Nw.Failed and then not Old.Failed else not Nw.Failed));

   --  A compaction begins. What the first instruction is depends on what Go asks for: the replacement of the segment,
   --  the removal of the segments of other generations, the files of the objects, or the first segment.
   procedure Begin_Compact (C : out Compact_Context; X : Compact_In; Ins : out Instr)
   with
     Pre  => In_Ok (X),
     Post =>
       Valid_Compact (C)
       and then C.Cfg = X
       and then C.Phase /= Ph_Idle
       and then not C.Failed
       and then not C.Stopped
       and then not C.Switched
       and then Ins.Kind /= K_None
       and then Ins = Instr_Of (C)
       and then (if X.Replace
                 then Ins.Kind = K_Create and then Ins.Role = R_Seg_Temp
                 elsif X.N_Other > 0
                 then Ins.Kind = K_Remove and then Ins.Role = R_Other_Seg and then Ins.Index = 0
                 elsif X.Files
                 then Ins.Kind = K_Want and then Ins.Index = Want_Object
                 else Ins.Kind = K_Create and then Ins.Role = R_Gen_Seg and then Ins.Seg = 1);

   --  The outcome of the instruction that is waiting: the next instruction.
   procedure Next (C : in out Compact_Context; O : Outcome_Kind; Ins : out Instr)
   with
     Pre  => Valid_Compact (C) and then Outcome_Ok (C.Phase, O),
     Post => Compact_Post (C'Old, C, O, Ins);

   --  The item that Go offers when the core asks for it (K_Want): the next instruction.
   procedure Offer (C : in out Compact_Context; X : Offer_Item; Ins : out Instr)
   with
     Pre  => Valid_Compact (C) and then Is_Want (C.Phase) and then Offer_Ok (C, X),
     Post => Offer_Post (C'Old, C, X, Ins);
end Core.Compact_Order;
