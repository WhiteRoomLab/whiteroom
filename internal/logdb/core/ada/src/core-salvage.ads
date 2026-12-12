with Core.Failures;
with Core.Frames;
with Core.Headers;
with Core.Le;
with Core.Records;
with Core.Salvage_Frames;
with Core.Salvage_Seq;

--  The decisions of the salvage scan that need only bytes (go_salvage.go: checkpointFit, readSegment and decodeHeader,
--  scanBytes with findNext): for each segment of a generation whether the header is read, rescued or lost, and for
--  each place in its buffer whether a record is there, how many bytes cannot be read, and whether the log ends in a
--  torn tail. What the records mean for the state (the spans, the events, the truncation, the refusal) stays with the
--  caller, which is given one event at a time.
--
--  The proof (docs 3.6, proof 3): a torn tail is returned only at a frame whose CRC is not good, in the last segment
--  that the caller named, when the scan has reached the sequence number of the checkpoint (not Own_Lost), and when no
--  later frame of the segment is a record that can be the next one: a frame whose CRC verifies is never what Open would
--  cut, and no record that can be read is cut with it.
package Core.Salvage with SPARK_Mode, Pure is
   use Core.Le;
   use Core.Salvage_Frames;
   use type Failures.Failure_Kind;
   use type Failures.Reason;
   use type Salvage_Seq.Seq_State;

   ----------------------------------------------------------------------------------------------------------------
   --  The context of the scan of one generation: scalars, which the caller keeps between the calls

   Context_Magic : constant U64 := 16#7773_6C76_6374_7821#;

   type Context is record
      Q       : Salvage_Seq.Seq_State;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64;      --  the highest event number of the records read so far (lastEv)
      Salt    : U64;      --  of the segment that is scanned
      Pos     : Offset;   --  where the next frame starts
      Len     : Offset;   --  the length of the segment that is scanned
      Last    : Boolean;  --  it is the last segment of the generation
      Check   : U64;      --  of a context that scans a segment
   end record;

   function Check_Of (Len : Offset) return U64
   is (U64 (Len) xor Context_Magic);

   --  The context scans the segment whose bytes are B.
   function Context_Ok (C : Context; B : Bytes) return Boolean
   is (B'First = 0
       and then B'Last < Max_Len
       and then C.Len = B'Length
       and then C.Check = Check_Of (C.Len)
       and then C.Pos <= C.Len);

   function Begin_Context (Gen : U64; Use_Ck : Boolean; Ck_Seq : U64) return Context
   is (Context'
         (Q       => (Gen => Gen, Seq => 0, Base => Gen > 1, Part => 0),
          Use_Ck  => Use_Ck,
          Ck_Seq  => Ck_Seq,
          Last_Ev => 0,
          Salt    => 0,
          Pos     => 0,
          Len     => 0,
          Last    => False,
          Check   => 0));

   --  ownLost: the scan has not reached the sequence number of the checkpoint's record, which was synced (in a base the
   --  header of the first segment gives S, so this holds before that record is read): what cannot be read from here on
   --  may hold it, and is no torn tail.
   function Own_Lost (C : Context) return Boolean
   is (C.Use_Ck and then C.Q.Seq < C.Ck_Seq);

   ----------------------------------------------------------------------------------------------------------------
   --  The header of a segment

   --  decodeHeader: parseSegHeader that also reads a header whose CRC fails, with the salt that it has, if the first
   --  frame of the segment verifies with it (Rescued; only the salt is known then).
   procedure Decode_Header
     (B       : Bytes;
      P       : Params;
      Gen     : U64;
      Index   : U64;
      H       : out Headers.Seg_Header;
      Rescued : out Boolean;
      F       : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt or else F.Kind = Failures.Version)
       and then (F.Kind = Failures.Version) = Headers.Unreadable (B, 0, P, Headers.Magic_Seg)
       and then (if F.Kind = Failures.Version then F.Args (1) = U64 (Get32 (B, 8)))
       and then (if Rescued then F.Kind = Failures.Ok)
       and then (if F.Kind = Failures.Ok then B'Length >= Headers.Seg_Size);

   --  checkpointFit: whether the checkpoint, of the generation Gen, is used, and, if its record is in the log, the
   --  length of its frame. Present is false if the segment Seg of the checkpoint is not in the log; B is the segment
   --  otherwise. It is used even if its record cannot be read or its segment is gone, and not if the log has another
   --  record there. A segment header of a version that is not read fails (F is Version).
   procedure Checkpoint_Fit
     (Present : Boolean;
      B       : Bytes;
      P       : Params;
      Gen     : U64;
      Seg     : U64;
      Seq     : U64;
      Off     : U64;
      Rec_Crc : U32;
      Use_Ck  : out Boolean;
      N       : out Offset;
      F       : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Version)
       and then (if F.Kind = Failures.Version then not Use_Ck and then N = 0)
       and then (if N > 0 then Use_Ck);

   type Decision is (Scan, Scan_Rescued, Scan_First, Torn_Segment, Gap_Whole, Version_Error);

   --  What readSegment decides from the header of the segment at Index, whose bytes are B: it is scanned (C is then
   --  made to scan it, from the end of its header), or it is a segment that was being begun when the writer crashed
   --  (Torn_Segment), or the whole file cannot be read (Gap_Whole, F is why), or its header is of a version that is not
   --  read (Version_Error). Scan_Rescued says that the header was lost and its salt rescued; Scan_First that the
   --  segment is the first of a base, whose sequence number it gives, so that C has it.
   procedure Segment_Header
     (B         : Bytes;
      P         : Params;
      Index     : U64;
      Last      : Boolean;
      C         : in out Context;
      D         : out Decision;
      Salt      : out U64;
      First_Seq : out U64;
      F         : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len,
     Post =>
       (case D is
          when Scan | Scan_Rescued | Scan_First =>
            Context_Ok (C, B)
            and then C.Pos = Headers.Seg_Size
            and then C.Salt = Salt
            and then C.Last = Last
            and then B'Length >= Headers.Seg_Size,
          when others                           => C.Check = 0)
       and then (if D = Gap_Whole then F.Kind = Failures.Corrupt)
       and then (if D = Version_Error then F.Kind = Failures.Version)
       and then C.Q.Gen = C'Old.Q.Gen
       and then C.Use_Ck = C'Old.Use_Ck
       and then C.Ck_Seq = C'Old.Ck_Seq
       and then C.Last_Ev = C'Old.Last_Ev;

   ----------------------------------------------------------------------------------------------------------------
   --  The scan of the records of a segment

   type Event_Kind is (Segment_End, Record_Found, Gap, Torn, Gap_To_End);

   type Event is record
      Kind       : Event_Kind;
      Off        : Offset;                    --  where the record or the bytes that cannot be read start
      Len        : Offset;                    --  of the frame of a record; of the bytes that cannot be read
      Pad        : Offset;                    --  bytes of padding of a record, if they are not zero
      Crc        : U32;                       --  of the frame of a record
      Body_Len   : U32;
      Info       : Records.Body_Info;         --  of a record
      Lost       : Boolean;                   --  records are missing before it
      Was_Base   : Boolean;                   --  it came in the base
      Lost_First : U64;
      Lost_Last  : U64;
      Ev_Lo      : U64;                       --  the events that a record has (eventBounds)
      Ev_Hi      : U64;
      Why        : Failures.Failure;          --  why the bytes cannot be read
      Q          : Salvage_Seq.Seq_State;     --  the order after the step
      Last_Ev    : U64;                       --  and the last event number
   end record;

   --  Every frame that starts 8 bytes or more after Off, a multiple of 8 bytes after, and that findNext looks at, is
   --  not a record that can be the next one.
   function Nothing_Follows
     (B       : Bytes;
      Off     : Offset;
      Salt    : U64;
      P       : Params;
      Q       : Salvage_Seq.Seq_State;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64) return Boolean
   is (for all A in Offset range Off + 8 .. B'Last =>
         (if A + 16 <= B'Last and then (A - Off) mod 8 = 0
          then not Accepts_At (B, A, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev)))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then Off <= Max_Len;

   --  findNext: the first offset after Off, in the segment B, of a frame that is a record that can be the next one.
   procedure Find_Next
     (B       : Bytes;
      Off     : Offset;
      Salt    : U64;
      P       : Params;
      Q       : Salvage_Seq.Seq_State;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64;
      At_Pos  : out Offset;
      Found   : out Boolean)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Off <= B'Last + 1,
     Post =>
       (if Found
        then
          At_Pos >= Off + 8
          and then (At_Pos - Off) mod 8 = 0
          and then At_Pos + 16 <= B'Last
          and then Accepts_At (B, At_Pos, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev)
        else Nothing_Follows (B, Off, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev));

   --  scanBytes, one event at a time: the record at the position of C, or the bytes that cannot be read up to the next
   --  record, or a torn tail, or the bytes that cannot be read up to the end. The scan ends with the last two, and
   --  with Segment_End, which is returned from the end of the segment on.
   procedure Next (B : Bytes; P : Params; C : in out Context; E : out Event)
   with
     Pre  => Valid (P) and then Context_Ok (C, B),
     Post =>
       Context_Ok (C, B)
       and then C.Salt = C'Old.Salt
       and then C.Last = C'Old.Last
       and then C.Use_Ck = C'Old.Use_Ck
       and then C.Ck_Seq = C'Old.Ck_Seq
       and then C.Pos >= C'Old.Pos
       and then E.Q = C.Q
       and then E.Last_Ev = C.Last_Ev
       and then (case E.Kind is
                   when Segment_End  => C'Old.Pos = C'Old.Len and then C = C'Old,
                   when Record_Found =>
                     E.Off = C'Old.Pos
                     and then Accepts_At
                                (B, E.Off, C'Old.Salt, P, C'Old.Q, C'Old.Use_Ck, C'Old.Ck_Seq, C'Old.Last_Ev)
                     and then E.Len > 0
                     and then C.Pos = C'Old.Pos + E.Len,
                   when Gap          =>
                     E.Off = C'Old.Pos
                     and then E.Len > 0
                     and then C.Pos = C'Old.Pos + E.Len
                     and then E.Why.Kind = Failures.Corrupt
                     and then not Accepts_At
                                    (B, E.Off, C'Old.Salt, P, C'Old.Q, C'Old.Use_Ck, C'Old.Ck_Seq, C'Old.Last_Ev)
                     and then Accepts_At
                                (B, C.Pos, C'Old.Salt, P, C'Old.Q, C'Old.Use_Ck, C'Old.Ck_Seq, C'Old.Last_Ev),
                   when Torn         =>
                     C'Old.Last
                     and then not Own_Lost (C'Old)
                     and then E.Off = C'Old.Pos
                     and then not Frames.Crc_Good (B, E.Off, C'Old.Salt, P)
                     and then not Frames.Valid_Frame (B, E.Off, C'Old.Salt, P)
                     and then Nothing_Follows
                                (B, E.Off, C'Old.Salt, P, C'Old.Q, C'Old.Use_Ck, C'Old.Ck_Seq, C'Old.Last_Ev)
                     and then C.Pos = C.Len,
                   when Gap_To_End   =>
                     E.Off = C'Old.Pos
                     and then E.Len > 0
                     and then C.Pos = C.Len
                     and then E.Why.Kind = Failures.Corrupt
                     and then not Accepts_At
                                    (B, E.Off, C'Old.Salt, P, C'Old.Q, C'Old.Use_Ck, C'Old.Ck_Seq, C'Old.Last_Ev)
                     and then Nothing_Follows
                                (B, E.Off, C'Old.Salt, P, C'Old.Q, C'Old.Use_Ck, C'Old.Ck_Seq, C'Old.Last_Ev));
end Core.Salvage;
