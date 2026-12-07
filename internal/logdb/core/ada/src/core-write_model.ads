--  What the write steps (Core.Write_Order) tell Go to do: the kinds of instruction, the roles of the files they name,
--  what a write writes, the points of the engine's hooks, and what Go answers (docs 3.6). The core names no file: Go
--  keeps the names, the salts and the bytes. Later phases append to the enumerations; the codes of core.h are the
--  positions.
package Core.Write_Model with SPARK_Mode, Pure is
   type Instr_Kind is
     (K_None,
      K_Create,      --  makes the file of Role (an object: Index; a segment: Gen, Seg, First)
      K_Write,       --  What, at Off, Size bytes
      K_Sync,
      K_Close,
      K_Rename,      --  the file of Role (a temporary file) to its name
      K_Remove,
      K_Truncate,    --  the segment to Off
      K_Mkdir,       --  the directory of objects/ with the byte Index
      K_Sync_Dir,
      K_Head_Write,
      K_Head_Sync,
      K_Point,       --  the hook Point is called
      K_Switch,      --  Go goes on in the segment of Role (its bookkeeping: the handle, the segment)
      K_Publish,     --  Go publishes the state
      K_Done,
      K_Fail,        --  the operation's first error
      K_Stop,        --  stopped: the last error is the cause, or the stop that came before
      K_Mark,        --  Go marks the checkpoint as the last one
      K_Checkpoint,  --  Go writes a checkpoint of the state that it has published, in the context of the checkpoint
      K_Want);       --  Go offers the next item (Index says which: Core.Compact_Order)

   function Is_Write (K : Instr_Kind) return Boolean
   is (K in K_Create | K_Write | K_Rename | K_Remove | K_Truncate | K_Mkdir | K_Head_Write);

   type Role_Kind is
     (R_None,
      R_Obj_Temp,   --  the temporary file of the object Index of the commit
      R_Obj_Dir,    --  the directory of objects/ with the byte Index
      R_Objects,
      R_Cur_Seg,    --  the segment that the next record goes in
      R_New_Seg,    --  the segment of a rollover, Gen, Seg, First
      R_Seg_Temp,   --  the temporary file of a replacement of the current segment
      R_Torn_Seg,   --  the torn last segment that Open removes: Gen, Seg
      R_Log,
      R_Root,       --  the engine's directory
      R_Head,
      R_Ckp_Temp,   --  the temporary file of a checkpoint
      R_Other_Seg,  --  a segment of another generation that a compaction removes: the Index-th, the last first
      R_Gen_Seg,    --  a segment of the new generation of a compaction, Gen, Seg, First
      R_Old_Seg);   --  a segment of the old generation that a compaction removes: the Index-th, the last first

   type What_Kind is (W_None, W_Obj_Data, W_Seg_Header, W_Frame, W_Ckp_Body, W_Ckp_Header, W_Base_Frame);

   type Point_Kind is
     (P_None,
      P_Objects,
      P_Written,
      P_Synced,
      P_Published,
      P_Ckp_Synced,
      P_Ckp_Renamed,
      P_Ckp_Done,
      P_Compact_Base,
      P_Compact_Base_End,
      P_Compact_Checkpoint,
      P_Compact_Delete);

   --  What Go answers: Ok; Failed (the I/O failed); Aborted (the hook of a point returned an error).
   type Outcome_Kind is (O_Ok, O_Failed, O_Aborted);

   type Instr is record
      Kind   : Instr_Kind := K_None;
      Role   : Role_Kind := R_None;
      What   : What_Kind := W_None;
      Point  : Point_Kind := P_None;
      Ignore : Boolean := False;   --  Go does not look at the outcome
      Count  : Boolean := False;   --  a failed outcome is counted (a head write)
      Index  : U64 := 0;
      Gen    : U64 := 0;
      Seg    : U64 := 0;
      First  : U64 := 0;
      Off    : Offset := 0;
      Size   : Offset := 0;
   end record;

   Null_Instr : constant Instr :=
     (Kind   => K_None,
      Role   => R_None,
      What   => W_None,
      Point  => P_None,
      Ignore => False,
      Count  => False,
      Index  => 0,
      Gen    => 0,
      Seg    => 0,
      First  => 0,
      Off    => 0,
      Size   => 0);

   --  The directories of objects/ whose names are known to be durable.
   type Dir_Set is array (Byte) of Boolean;

   No_Dirs : constant Dir_Set := [others => False];

   function With_Dir (S : Dir_Set; B : Byte) return Dir_Set
   is (S with delta B => True);

   --  The directories of a commit's files, in the order of their first object: the object Index of the commit that
   --  starts a directory. At most one entry for each byte.
   type Dir_Entry is record
      Dir   : Byte;
      First : Offset;
   end record;

   type Dir_Table is array (Offset range <>) of Dir_Entry;

   Max_Dirs : constant := 256;

   Empty_Table : constant Dir_Table (0 .. -1) := [others => (Dir => 0, First => 0)];

   function Dir_In (Tab : Dir_Table; B : Byte) return Boolean
   is (for some I in Tab'Range => Tab (I).Dir = B);

   --  The table of N file objects: the first object has the first entry, the entries start strictly later objects.
   function Table_Ok (Tab : Dir_Table; N : Offset) return Boolean
   is (Tab'First = 0
       and then Tab'Length <= Max_Dirs
       and then (if N = 0 then Tab'Length = 0 else Tab'Length >= 1 and then Tab (0).First = 0)
       and then (for all I in Tab'Range => Tab (I).First < N)
       and then (for all I in Tab'Range => (if I >= 1 then Tab (I - 1).First < Tab (I).First)));
end Core.Write_Model;
