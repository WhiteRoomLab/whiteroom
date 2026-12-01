with Core.Failures;
with Core.Frames;
with Core.Headers;
with Core.Lists;
with Core.Records;
with Core.Scans;
with Core.Sequences;

--  The read decisions of recover.go (decide, recover, fromCheckpoint, pairs, scanner, scan.run and scan.segment,
--  use, and checkFirstSegment) as a step protocol. Go keeps the I/O, the listing of log/, the application of the
--  records and the state. The core asks for bytes (Ev_Read), and hands Go each record to apply (Ev_Record); it keeps
--  no pointer: Go passes the list of the segments, the checkpoint and the head, and the bytes that the last Ev_Read
--  asked for, with every call, with the context that the core filled in.
--
--  Proof 3: a cut is made only at a frame whose CRC is not good, and after which no valid record follows (Scan_Step).
--  Proof 4: a cut or a removal is made only in the last segment of the generation, by a scan that has no head to stop
--  at (Scan_Step, Seg_Read_Step); the records that Ev_Record hands out follow the rules of Core.Sequences
--  (Rec_Body_Step). Each is a postcondition of the step that makes the decision; the context carries the decision to
--  the event that reports it (Valid_Ctx: nothing is cut or removed beside a head).
package Core.Decisions with SPARK_Mode, Pure is
   use Core.Lists;
   use Core.Scans;
   use type Failures.Failure_Kind;
   use type Failures.I64;
   use type Failures.Reason;
   use type Records.Counts;
   use type Sequences.State;

   subtype I64 is Failures.I64;

   --  The checkpoint (if it is valid and has been decoded) and the head of the writer that runs beside a reader (a
   --  reader's limit), as Go has decoded them.
   type Inputs is record
      P       : Params;
      Has_Ck  : Boolean;
      Ck      : Headers.Ckp_Header;
      Has_Lim : Boolean;
      Lim     : Headers.Head_Slot;
   end record;

   function Valid_Inputs (I : Inputs) return Boolean
   is (Valid (I.P)
       and then (if I.Has_Ck then Headers.Ckp_Fields_Ok (I.Ck))
       and then (if I.Has_Lim then Headers.Slot_Fields_Ok (I.Lim, I.Lim.Counter mod 2)));

   type Phase_Kind is
     (Ph_Gen,          --  the next generation, from the newest, is to be tried
      Ph_Ck_Read,      --  the bytes of the segment of the checkpoint's record are asked
      Ph_Ck_Body,      --  the frame of that record is valid: Go parses its body
      Ph_Ck_Lstat,     --  Go has the checkpoint's state and measures the segments before its record
      Ph_Seg_Read,     --  the bytes of a segment that the scan reads are asked
      Ph_Scan,         --  the records of the segment, from Off
      Ph_Rec_Body,     --  the frame at Off is valid: Go parses its body
      Ph_Next_Seg,     --  a segment is done: the next one, or the end of the scan
      Ph_First_Read,   --  the first 64 bytes of segment 1 of the chosen generation are asked
      Ph_Finished);    --  Ev_Done or Ev_Fail has been returned

   type Ckp_Status is (Ckp_As_Read, Ckp_Used, Ckp_Stale);

   type Context is record
      Phase     : Phase_Kind;
      Hi        : Offset;       --  the generations below this position of the list are untried
      Gen       : U64;          --  the generation under work
      Lo        : Offset;       --  where its segments start in the list
      Count     : Offset;       --  how many of them the scan has (after upTo and beforeGap)
      Gap       : U64;          --  the index that beforeGap found missing, or 0
      Ours      : Boolean;      --  the checkpoint is of this generation
      Via_Ck    : Boolean;      --  the scan goes on from the record of the checkpoint
      Capped    : Boolean;      --  the head is of this generation: the scan stops at its record
      Base_Only : Boolean;      --  the head is of an older generation: the scan stops after the base-end
      Shortcut  : Boolean;      --  the checkpoint is used as it is
      Ck_Idx    : Offset;       --  the segment of the checkpoint's record in the generation, or 0
      Lim_Idx   : Offset;       --  the segment of the head's record, if it is in the generation, or 0
      Scan_Cnt  : Offset;       --  how many segments the scan goes through
      I         : Offset;       --  the segment under scan, from 0; the next one, when a segment is done
      Blen      : Offset;       --  the length of the bytes that were read last
      Ask_Max   : I64;          --  how long they may be (-1: not bounded)
      Off       : Offset;       --  where the next frame is
      E         : Offset;       --  where the records of the bytes end
      Version   : U32;          --  of the header of the segment under scan
      First_Seq : U64;
      Salt      : U64;
      Seg_Recs  : U64;          --  the records of the segment under scan
      Total     : U64;          --  the records that the scan has handed out
      Q         : Sequences.State;
      St_Seq    : U64;          --  of the state that Go builds from the records: its last record
      St_Seg    : U64;
      St_End    : Offset;
      St_Crc    : U32;
      Stopped   : Boolean;      --  the scan ended in the middle of a segment
      Cut       : I64;          --  where the last segment has a torn tail, or -1
      Remove    : U64;          --  the index of a torn last segment, or 0
      Last_Seg  : U64;          --  the last segment that was done
      Last_End  : Offset;
      Ck_Stat   : Ckp_Status;
      Pend_Off  : Offset;       --  the valid frame whose body Go is to parse
      Pend_Len  : Offset;
      Pend_Body : Offset;
      Pend_Crc  : U32;
   end record;

   type Event_Kind is
     (Ev_None,
      Ev_Read,             --  Gen, Seg, Read_To (-1: to the end), Head_Read (the first 64 bytes)
      Ev_Generation,       --  Gen: a fresh state
      Ev_From_Checkpoint,  --  Gen, Seg (of the checkpoint's record), Pos (its end), and the header of that segment
      Ev_Record,           --  Seg, Pos, Frame_Len, Body_Len, Typ, Seq, Part, Ends, Crc
      Ev_Segment_End,      --  Gen, Seg, Pos (the end of its records), Records, and its header
      Ev_Ignored,          --  Gen: incomplete
      Ev_Done,             --  Gen, Seg (the last), Pos (its end), Records, Cut, Remove, Ck
      Ev_Fail,             --  Path, Gen, Seg, Fail
      Ev_Need_Body);       --  for the glue: Go does not see it

   type Path_Kind is (No_Path, Seg_Path, Ckp_Path, Head_Path, Log_Path);

   type Event is record
      Kind      : Event_Kind;
      Gen       : U64;
      Seg       : U64;
      Read_To   : I64;
      Head_Read : Boolean;
      Version   : U32;
      First_Seq : U64;
      Salt      : U64;
      Pos       : Offset;
      Frame_Len : Offset;
      Body_Len  : Offset;
      Typ       : Byte;
      Seq       : U64;
      Part      : U64;
      Ends      : Records.Counts;
      Crc       : U32;
      Records   : U64;
      Cut       : I64;
      Remove    : U64;
      Ck        : Ckp_Status;
      Path      : Path_Kind;
      Fail      : Failures.Failure;
   end record;

   Null_Event : constant Event :=
     (Kind      => Ev_None,
      Gen       => 0,
      Seg       => 0,
      Read_To   => -1,
      Head_Read => False,
      Version   => 0,
      First_Seq => 0,
      Salt      => 0,
      Pos       => 0,
      Frame_Len => 0,
      Body_Len  => 0,
      Typ       => 0,
      Seq       => 0,
      Part      => 0,
      Ends      => (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0),
      Crc       => 0,
      Records   => 0,
      Cut       => -1,
      Remove    => 0,
      Ck        => Ckp_As_Read,
      Path      => No_Path,
      Fail      =>
        (Kind        => Failures.Ok,
         Code        => Failures.None,
         Args        => [0, 0, 0, 0],
         Span_Off    => [0, 0],
         Span_Len    => [0, 0],
         File_Offset => -1));

   --  The scan is of the mode of the head: bounded by the head's record in this generation (Capped), by the end of
   --  the base (Base_Only), or not at all.
   function Mode_Ok (C : Context; Inp : Inputs) return Boolean
   is (((C.Capped or else C.Base_Only) = Inp.Has_Lim) and then not (C.Capped and then C.Base_Only));

   --  The inputs are valid, and the list is of the right form to be indexed.
   function Env_Ok (Inp : Inputs; Segs : Seg_List) return Boolean
   is (Valid_Inputs (Inp) and then Segs'First = 0 and then Segs'Last < Max_List);

   --  The numbers of the context are in the bounds of the list (of N segments) and of the positions.
   function Bounds_Ok (C : Context; N : Offset) return Boolean
   is (N <= Max_List
       and then C.Hi <= N
       and then C.Lo <= N
       and then C.Count <= N - C.Lo
       and then C.Scan_Cnt <= C.Count
       and then C.I <= C.Scan_Cnt
       and then C.Ck_Idx <= C.Count
       and then C.Lim_Idx <= C.Count
       and then C.Cut >= -1
       and then C.Blen <= Max_Len
       and then C.St_End <= Max_Len
       and then C.Last_End <= Max_Len);

   --  Nothing is cut or removed when a head bounds the scan.
   function Gen_Ok (C : Context; Inp : Inputs) return Boolean
   is ((if C.Cut >= 0 or else C.Remove > 0 then not Inp.Has_Lim)
       and then (if C.Capped or else C.Base_Only then Inp.Has_Lim));

   --  What the phase needs of the context, with the bytes of Blen.
   function Phase_Ok (C : Context; Inp : Inputs; Blen : Offset) return Boolean
   is (case C.Phase is
         when Ph_Gen | Ph_Finished        => True,
         when Ph_Ck_Read                  =>
           Mode_Ok (C, Inp) and then Inp.Has_Ck and then C.Ck_Idx >= 1 and then C.I = 0 and then C.Scan_Cnt = 0,
         when Ph_Ck_Body                  =>
           Mode_Ok (C, Inp)
           and then C.I = 0
           and then C.Scan_Cnt = 0
           and then Inp.Has_Ck
           and then C.Ck_Idx >= 1
           and then C.Blen = Blen
           and then C.Pend_Len <= C.Blen
           and then C.Pend_Off <= C.Blen - C.Pend_Len
           and then C.Pend_Len >= 24
           and then C.Pend_Body >= 9
           and then C.Pend_Body <= C.Pend_Len - 8,
         when Ph_Ck_Lstat                 =>
           Mode_Ok (C, Inp)
           and then C.Q.Gen = C.Gen
           and then C.Cut = -1
           and then C.Remove = 0
           and then C.I = 0
           and then C.Scan_Cnt = 0
           and then Inp.Has_Ck
           and then C.Ck_Idx >= 1
           and then C.Blen = Blen
           and then C.St_End <= C.Blen,
         when Ph_Next_Seg | Ph_First_Read =>
           Mode_Ok (C, Inp)
           and then C.Q.Gen = C.Gen
           and then (C.Capped or else C.Scan_Cnt = C.Count)
           and then (if C.Cut >= 0 then C.Stopped and then C.I = C.Scan_Cnt and then C.Scan_Cnt = C.Count)
           and then (if C.Remove > 0 then C.Stopped and then C.I + 1 = C.Scan_Cnt and then C.Scan_Cnt = C.Count),
         when Ph_Seg_Read                 =>
           Mode_Ok (C, Inp)
           and then C.Q.Gen = C.Gen
           and then C.Cut = -1
           and then C.Remove = 0
           and then (C.Capped or else C.Scan_Cnt = C.Count)
           and then C.I < C.Scan_Cnt,
         when Ph_Scan                     =>
           Mode_Ok (C, Inp)
           and then C.Q.Gen = C.Gen
           and then C.Cut = -1
           and then C.Remove = 0
           and then (C.Capped or else C.Scan_Cnt = C.Count)
           and then C.I < C.Scan_Cnt
           and then C.Blen = Blen
           and then C.E <= C.Blen
           and then C.Off <= C.E
           and then (C.E = C.Blen or else (C.Capped and then C.I + 1 = C.Scan_Cnt)),
         when Ph_Rec_Body                 =>
           Mode_Ok (C, Inp)
           and then C.Q.Gen = C.Gen
           and then C.Cut = -1
           and then C.Remove = 0
           and then (C.Capped or else C.Scan_Cnt = C.Count)
           and then C.I < C.Scan_Cnt
           and then C.Blen = Blen
           and then C.E <= C.Blen
           and then C.Pend_Off = C.Off
           and then (C.E = C.Blen or else (C.Capped and then C.I + 1 = C.Scan_Cnt))
           and then C.Pend_Len <= C.E
           and then C.Pend_Off <= C.E - C.Pend_Len
           and then C.Pend_Len >= 24
           and then C.Pend_Body >= 9
           and then C.Pend_Body <= C.Pend_Len - 8);

   --  Where the context can be used: the list (of N segments) and the bytes (of Blen) are those that it was made for.
   function Valid_Ctx (C : Context; Inp : Inputs; N : Offset; Blen : Offset) return Boolean
   is (Blen <= Max_Len and then Bounds_Ok (C, N) and then Gen_Ok (C, Inp) and then Phase_Ok (C, Inp, Blen));

   --  decide begins: the generations are tried from the newest, which is at the end of the list of N segments.
   procedure Begin_Decision (C : out Context; N : Offset)
   with
     Pre  => N <= Max_List,
     Post =>
       C.Phase = Ph_Gen
       and then C.Hi = N
       and then C.Lo = 0
       and then C.Count = 0
       and then C.Ck_Idx = 0
       and then C.Lim_Idx = 0
       and then C.Scan_Cnt = 0
       and then C.I = 0
       and then C.Cut = -1
       and then C.Remove = 0
       and then C.Blen = 0
       and then C.St_End = 0
       and then C.Last_End = 0;

   --  The next event. Go calls it again after it has done what the event says, with the bytes of the last Ev_Read and
   --  the same list, checkpoint and head. It is not called in the phases of the body: Ev_Need_Body is answered by
   --  Next_Body, and Go does not see it.
   procedure Next
     (C      : in out Context;
      Inp    : Inputs;
      Segs   : Seg_List;
      Buf    : Bytes;
      Absent : Boolean;
      Ev     : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs)
       and then Sorted (Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase /= Ph_Ck_Body
       and then C.Phase /= Ph_Rec_Body
       and then C.Phase /= Ph_Finished,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None;

   --  The body of the pending frame has been parsed (parseBody): Info if F is Ok, else why not.
   procedure Next_Body
     (C    : in out Context;
      Inp  : Inputs;
      Segs : Seg_List;
      Buf  : Bytes;
      Info : Records.Body_Info;
      F    : Failures.Failure;
      Ev   : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs)
       and then Sorted (Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then (C.Phase = Ph_Ck_Body or else C.Phase = Ph_Rec_Body)
       and then (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (if F.Kind = Failures.Ok then Info.Typ >= 1 and then Info.Typ <= 3),
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None;

   ----------------------------------------------------------------------------------------------------------------
   --  The steps that make the decisions of proofs 3 and 4.

   --  The header of the segment that the scan has read: a header that is not valid is the end of a segment that was
   --  being made when the machine crashed, if the rest of the file is zeros and it is the last: Remove, unless a head
   --  bounds the scan.
   procedure Seg_Read_Step
     (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs) and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase = Ph_Seg_Read,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None
       and then (if C.Remove /= C'Old.Remove
                 then
                   not Inp.Has_Lim
                   and then C'Old.I + 1 = C'Old.Scan_Cnt
                   and then C'Old.Scan_Cnt = C'Old.Count
                   and then C.Remove = Segs (C'Old.Lo + C'Old.I).Index
                   and then not Headers.Seg_Accepts (Buf, Inp.P, C'Old.Gen, C.Remove)
                   and then (for all J in Offset range 64 .. Buf'Last => Buf (J) = 0));

   --  The next record: its frame is valid (the body is for Go to parse, Ev_Need_Body), or it is not, and then the
   --  scan stops, cutting at the frame if the machine may have crashed while it was written, or fails.
   procedure Scan_Step
     (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs) and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase = Ph_Scan,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None
       and then C.Remove = C'Old.Remove
       and then (if C.Cut /= C'Old.Cut
                 then
                   not Inp.Has_Lim
                   and then C'Old.I + 1 = C'Old.Scan_Cnt
                   and then C'Old.Scan_Cnt = C'Old.Count
                   and then C.Cut = I64 (C'Old.Off)
                   and then not Crc_Good (Buf, C'Old.Off, C'Old.Salt, Inp.P)
                   and then not Frames.Valid_Frame (Buf, C'Old.Off, C'Old.Salt, Inp.P)
                   and then (for all K in Offset range 1 .. Scan_Count (Buf'Length, C'Old.Off) =>
                               not Follows_At (Buf, C'Old.Off + 8 * K, C'Old.Salt, Inp.P, C'Old.Q)))
       and then (if C'Old.E = Buf'Length
                   and then C'Old.Off < C'Old.E
                   and then not (C'Old.Base_Only and then not C'Old.Q.Base)
                   and then Crc_Good (Buf, C'Old.Off, C'Old.Salt, Inp.P)
                 then C.Cut = C'Old.Cut and then (Ev.Kind = Ev_Need_Body or else Ev.Kind = Ev_Fail));

   --  checkFirstSegment: the first 64 bytes of segment 1 of the generation that was chosen are not there (Absent) or
   --  do not have a version that the program does not read. Ev_Done reports what the scan has decided.
   procedure First_Read_Step
     (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Absent : Boolean; Ev : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase = Ph_First_Read,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None
       and then (if Ev.Kind = Ev_Done
                 then
                   Ev.Cut = C'Old.Cut
                   and then Ev.Remove = C'Old.Remove
                   and then (if Ev.Cut >= 0 or else Ev.Remove > 0
                             then not Inp.Has_Lim and then C'Old.Scan_Cnt = C'Old.Count)
                   and then (if Ev.Cut >= 0 then C'Old.I = C'Old.Count)
                   and then (if Ev.Remove > 0 then C'Old.I + 1 = C'Old.Count));

   --  The body of the frame at Off is valid (Next_Body): it is the next record if it follows the rules of the
   --  sequence, and Go applies it.
   procedure Rec_Body_Step
     (C    : in out Context;
      Inp  : Inputs;
      Segs : Seg_List;
      Buf  : Bytes;
      Info : Records.Body_Info;
      F    : Failures.Failure;
      Ev   : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs) and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase = Ph_Rec_Body
       and then (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (if F.Kind = Failures.Ok then Info.Typ >= 1 and then Info.Typ <= 3),
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None
       and then (if Ev.Kind = Ev_Record
                 then
                   Sequences.Rules (C'Old.Q, Ev.Typ, Ev.Seq, Ev.Part, Ev.Ends.Parts, C.Q)
                   and then Ev.Typ = Info.Typ
                   and then Ev.Seq = Info.Seq
                   and then Ev.Part = Info.Part
                   and then Ev.Ends = Info.Ends
                   and then C.Q.Gen = C'Old.Q.Gen);
end Core.Decisions;
