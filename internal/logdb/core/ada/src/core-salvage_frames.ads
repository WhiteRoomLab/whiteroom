with Core.Bodies;
with Core.Failures;
with Core.Frames;
with Core.Le;
with Core.Pieces;
with Core.Records;
with Core.Salvage_Seq;
with Core.Uvs;

--  readFrame and accepts of the salvage scan (salvage.go) for the frame at a position of a segment buffer: the frame,
--  its body, whether the record can be the next one, and the events that it has.
--
--  The decoders of Core.Frames and Core.Records read a buffer whose first byte is the frame or the body. Here the
--  frame is somewhere in the segment and its body is a slice of the segment: the provers cannot tell the CRC of a
--  slice from that of a copy with the same bytes, so the predicates and the decoders below read the segment at a
--  position, as the views of Core.Bodies do, and say what they say of the very slice that they are called with.
package Core.Salvage_Frames with SPARK_Mode, Pure is
   use Core.Bodies;
   use Core.Le;
   use Core.Pieces;
   use Core.Records;
   use Core.Uvs;
   use type Failures.Failure;
   use type Failures.Failure_Kind;
   use type Failures.I64;
   use type Failures.Reason;

   ----------------------------------------------------------------------------------------------------------------
   --  The frame

   --  The frame at Pos has a length in the bound, bytes enough, and the CRC of its salt, its length and its body:
   --  what readFrame calls a frame. Its padding may be damaged; Core.Frames.Valid_Frame says that it is not.
   function Crc_Good (B : Bytes; Pos : Offset; Salt : U64; P : Params) return Boolean
   is (Frames.Length_Ok (B, Pos, P)
       and then Fits (B, Pos, Frames.Frame_Len (Frames.Len_At (B, Pos)))
       and then Get32 (B, Pos + 4)
                = Frames.Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Frames.Len_At (B, Pos))))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then Pos <= Max_Len;

   --  parseFrame at Pos. Body_Len and N are the length of the body and of the frame whenever the length field is
   --  valid, also with a reason, and 0 otherwise. Pad is the number of bytes of padding of a frame whose CRC is good
   --  and whose padding is not all zero (reason Nonzero_Padding), and 0 otherwise. A frame that a crash can leave
   --  (Core.Frames.May_Be_Torn) is exactly one whose CRC is not good.
   procedure Read_Frame
     (B        : Bytes;
      Pos      : Offset;
      Salt     : U64;
      P        : Params;
      Body_Len : out U32;
      N        : out Offset;
      Pad      : out Offset;
      F        : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Last + 1,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = Frames.Valid_Frame (B, Pos, Salt, P)
       and then (F.Kind = Failures.Corrupt and then Frames.May_Be_Torn (F.Code)) = not Crc_Good (B, Pos, Salt, P)
       and then (if F.Kind = Failures.Ok then F.Code = Failures.None)
       and then (if F.Kind = Failures.Corrupt
                 then
                   (F.Code = Failures.Truncated_Record
                    or else F.Code = Failures.Bad_Record_Length
                    or else F.Code = Failures.Bad_Record_CRC
                    or else F.Code = Failures.Nonzero_Padding))
       and then Body_Len = (if Frames.Length_Ok (B, Pos, P) then Get32 (B, Pos) else 0)
       and then N = (if Frames.Length_Ok (B, Pos, P) then Frames.Frame_Len (Frames.Len_At (B, Pos)) else 0)
       and then (if F.Code = Failures.Nonzero_Padding then Pad = N - 8 - Offset (Body_Len) else Pad = 0);

   ----------------------------------------------------------------------------------------------------------------
   --  The body of a record in a slice of a segment, whose positions are those of the segment

   --  A body that has its type and its sequence number.
   function Start_Ok (S : Bytes) return Boolean
   is (S'Last < Max_Len and then S'Length >= Min_Body);

   --  Everything before the first op of a commit or a base, or the whole of a base-end.
   function Head_Ok_At (S : Bytes) return Boolean
   is (case S (S'First) is
         when Typ_Commit   => Uv_Ok (S, S'First + Min_Body),
         when Typ_Base     => Uv_Ok (S, S'First + Min_Body) and then Uv_Ok (S, Uv_Next (S, S'First + Min_Body)),
         when Typ_Base_End =>
           Be_Ok (S, S'First + Min_Body) and then Be_Next (S, S'First + Min_Body) = S'Last + 1,
         when others       => False)
   with Pre => Start_Ok (S);

   function Info_At (S : Bytes) return Body_Info
   is (case S (S'First) is
         when Typ_Commit   =>
           Body_Info'
             (Typ       => Typ_Commit,
              Seq       => Get64 (S, S'First + 1),
              Part      => 0,
              Ends      => Null_Counts,
              Op_Count  => Uv_Val (S, S'First + Min_Body),
              Ops_First => Uv_Next (S, S'First + Min_Body)),
         when Typ_Base     =>
           Body_Info'
             (Typ       => Typ_Base,
              Seq       => Get64 (S, S'First + 1),
              Part      => Uv_Val (S, S'First + Min_Body),
              Ends      => Null_Counts,
              Op_Count  => Uv_Val (S, Uv_Next (S, S'First + Min_Body)),
              Ops_First => Uv_Next (S, Uv_Next (S, S'First + Min_Body))),
         when Typ_Base_End =>
           Body_Info'
             (Typ       => Typ_Base_End,
              Seq       => Get64 (S, S'First + 1),
              Part      => 0,
              Ends      => Be_Of (S, S'First + Min_Body),
              Op_Count  => 0,
              Ops_First => S'Last + 1),
         when others       => Null_Info)
   with Pre => Start_Ok (S);

   --  parseBody: the head, and, for a commit or a base, the ops that the count says, which end where the body ends.
   function Body_Ok_At (S : Bytes) return Boolean
   is (Start_Ok (S)
       and then Head_Ok_At (S)
       and then (S (S'First) = Typ_Base_End
                 or else Walk (S, Info_At (S).Ops_First, Info_At (S).Op_Count) = S'Last + 1))
   with Ghost;

   --  The events of a record that the checkpoint covers, which checkEvents checks: they follow Last, as applying them
   --  would check, but with gaps. Typ and Seq are those of the record.
   function Violation (Last : U64; O : Op; Typ : Byte; Seq : U64) return Failures.Reason
   is (if O.Number <= Last or else O.Number = U64'Last
       then Failures.Event_Number
       elsif Typ = Typ_Commit and then O.Seq /= Seq
       then Failures.Event_Sequence_Exact
       elsif Typ = Typ_Base and then (O.Seq = 0 or else O.Seq > Seq)
       then Failures.Event_Sequence_Range
       else Failures.None);

   function Event_Ok (O : Op; Last : U64; Typ : Byte; Seq : U64) return Boolean
   is (Violation (Last, O, Typ, Seq) = Failures.None);

   --  The N ops that start at P are events that checkEvents accepts, after the event number Last.
   function Events_Ok (S : Bytes; P : Offset; N : U64; Last : U64; Typ : Byte; Seq : U64) return Boolean
   is (if N = 0
       then True
       elsif P <= S'Last and then Op_Ok (S, P)
       then
         (if Op_Of (S, P).Code = Code_Event
          then
            Event_Ok (Op_Of (S, P), Last, Typ, Seq)
            and then Events_Ok (S, Op_Next (S, P), N - 1, Op_Of (S, P).Number, Typ, Seq)
          else Events_Ok (S, Op_Next (S, P), N - 1, Last, Typ, Seq))
       else True)
   with Ghost, Pre => In_Buf (S, P), Subprogram_Variant => (Decreases => N);

   --  Whether the events of the record are checked: the checkpoint covers it.
   function Checked (Use_Ck : Boolean; Ck_Seq, Seq : U64) return Boolean
   is (Use_Ck and then Seq <= Ck_Seq);

   --  What the walk over the ops has found: the number of the last event, the lowest and the highest event number
   --  (eventBounds: 0 and 0 if there is none; Lo stays 0 after an event numbered 0), and the first event that
   --  checkEvents refuses, if the events are checked.
   type Ev_State is record
      Last : U64;
      Lo   : U64;
      Hi   : U64;
      Why  : Failures.Reason;
      A1   : U64;
      A2   : U64;
   end record;

   function Ev_Start (Last : U64) return Ev_State
   is (Ev_State'(Last => Last, Lo => 0, Hi => 0, Why => Failures.None, A1 => 0, A2 => 0));

   function Ev_Step (St : Ev_State; O : Op; Chk : Boolean; Typ : Byte; Seq : U64) return Ev_State
   is (if O.Code /= Code_Event
       then St
       else
         Ev_State'
           (Last => O.Number,
            Lo   => (if St.Lo = 0 then O.Number else St.Lo),
            Hi   => O.Number,
            Why  =>
              (if St.Why /= Failures.None or else not Chk then St.Why else Violation (St.Last, O, Typ, Seq)),
            A1   =>
              (if St.Why /= Failures.None or else not Chk or else Event_Ok (O, St.Last, Typ, Seq)
               then St.A1
               elsif Violation (St.Last, O, Typ, Seq) = Failures.Event_Number
               then O.Number
               else O.Seq),
            A2   =>
              (if St.Why /= Failures.None or else not Chk or else Event_Ok (O, St.Last, Typ, Seq)
               then St.A2
               elsif Violation (St.Last, O, Typ, Seq) = Failures.Event_Number
               then St.Last + 1
               else Seq)))
   with
     Post =>
       (Ev_Step'Result.Why = Failures.None)
       = (St.Why = Failures.None
          and then (not Chk or else O.Code /= Code_Event or else Event_Ok (O, St.Last, Typ, Seq)))
       and then Ev_Step'Result.Last = (if O.Code = Code_Event then O.Number else St.Last)
       and then (if St.Why /= Failures.None then Ev_Step'Result.Why = St.Why);

   --  The body S of a record, which has to be read whole: parseBody, and the events that the record has. Info is the
   --  type, the sequence number and the counts. If the events of the record are checked (the checkpoint covers it:
   --  Use_Ck and its sequence number at most Ck_Seq), Ev.Why says whether the events follow Last_Ev.
   procedure Read_Record
     (S       : Bytes;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64;
      Info    : out Body_Info;
      Ev      : out Ev_State;
      F       : out Failures.Failure)
   with
     Pre  => S'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = Body_Ok_At (S)
       and then (if F.Kind = Failures.Ok
                 then
                   Info = Info_At (S)
                   and then (if Checked (Use_Ck, Ck_Seq, Info.Seq)
                             then
                               (Ev.Why = Failures.None)
                               = Events_Ok (S, Info.Ops_First, Info.Op_Count, Last_Ev, Info.Typ, Info.Seq)
                             else Ev.Why = Failures.None));

   ----------------------------------------------------------------------------------------------------------------
   --  A frame that is a record that can be the next

   --  The frame at At_Pos is a record that the order Q takes as the next one (readFrame has no reason, and accepts
   --  none), the checkpoint, if it is used, having the events up to Last_Ev.
   function Rec_Accepts (S : Bytes; Q : Salvage_Seq.Seq_State; Use_Ck : Boolean; Ck_Seq, Last_Ev : U64) return Boolean
   is (Body_Ok_At (S)
       and then Salvage_Seq.Follow
                  (Q, Info_At (S).Typ, Info_At (S).Seq, Info_At (S).Part, Info_At (S).Ends.Parts).Why
                = Failures.None
       and then (if Checked (Use_Ck, Ck_Seq, Info_At (S).Seq)
                 then
                   Events_Ok
                     (S, Info_At (S).Ops_First, Info_At (S).Op_Count, Last_Ev, Info_At (S).Typ, Info_At (S).Seq)))
   with Ghost, Pre => S'Last < Max_Len;

   function Accepts_At
     (B       : Bytes;
      At_Pos  : Offset;
      Salt    : U64;
      P       : Params;
      Q       : Salvage_Seq.Seq_State;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64) return Boolean
   is (Crc_Good (B, At_Pos, Salt, P)
       and then Rec_Accepts
                  (B (At_Pos + 8 .. At_Pos + 7 + Frames.Len_At (B, At_Pos)), Q, Use_Ck, Ck_Seq, Last_Ev))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then At_Pos <= Max_Len;

   type Probe_Result is record
      Frame_Ok : Boolean;               --  the CRC of the frame is good
      Torn     : Boolean;               --  the frame is one that a crash can leave
      Accepted : Boolean;               --  a record that can be the next one
      N        : Offset;                --  the length of the frame, if there is a valid length field
      Body_Len : U32;
      Pad      : Offset;
      Crc      : U32;                   --  of the frame, if its CRC is good
      Info     : Body_Info;             --  of a record whose body can be read
      Ev       : Ev_State;
      Fol      : Salvage_Seq.Follow_Result;
      Why      : Failures.Failure;      --  why it is not a record that can be the next one
   end record;

   Null_Probe : constant Probe_Result :=
     (Frame_Ok => False,
      Torn     => False,
      Accepted => False,
      N        => 0,
      Body_Len => 0,
      Pad      => 0,
      Crc      => 0,
      Info     =>
        (Typ       => 0,
         Seq       => 0,
         Part      => 0,
         Ends      => (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0),
         Op_Count  => 0,
         Ops_First => 0),
      Ev       => (Last => 0, Lo => 0, Hi => 0, Why => Failures.None, A1 => 0, A2 => 0),
      Fol      => (Lost => False, Why => Failures.None, A1 => 0, A2 => 0),
      Why      =>
        (Kind        => Failures.Ok,
         Code        => Failures.None,
         Args        => [0, 0, 0, 0],
         Span_Off    => [0, 0],
         Span_Len    => [0, 0],
         File_Offset => -1));

   --  readFrame and accepts for the frame at Pos.
   procedure Probe
     (B       : Bytes;
      Pos     : Offset;
      Salt    : U64;
      P       : Params;
      Q       : Salvage_Seq.Seq_State;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64;
      R       : out Probe_Result)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Last + 1,
     Post =>
       R.Frame_Ok = Crc_Good (B, Pos, Salt, P)
       and then R.Torn = not Crc_Good (B, Pos, Salt, P)
       and then R.Accepted = Accepts_At (B, Pos, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev)
       and then (if R.Frame_Ok
                 then R.N = Frames.Frame_Len (Frames.Len_At (B, Pos)) and then Fits (B, Pos, R.N))
       and then (if R.Accepted then R.Frame_Ok and then not R.Torn and then R.Why = Failures.No_Failure)
       and then (if not R.Accepted then R.Why.Kind = Failures.Corrupt);

   type Whole_Result is record
      Frame_Ok : Boolean;   --  the CRC of the frame is good
      Rec_Ok   : Boolean;   --  and the body can be read whole
      N        : Offset;    --  the length of the frame, if the length field is valid
      Body_Len : U32;
      Pad      : Offset;
      Info     : Body_Info;
      Ev       : Ev_State;
   end record;

   --  readFrame without accepts: the frame at Pos with its body read whole. Info is the head of the body if it can be
   --  read.
   procedure Read_Whole (B : Bytes; Pos : Offset; Salt : U64; P : Params; W : out Whole_Result)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Last + 1,
     Post =>
       W.Frame_Ok = Crc_Good (B, Pos, Salt, P)
       and then (if W.Rec_Ok then W.Frame_Ok)
       and then (if W.Frame_Ok then W.N = Frames.Frame_Len (Frames.Len_At (B, Pos)));
end Core.Salvage_Frames;
