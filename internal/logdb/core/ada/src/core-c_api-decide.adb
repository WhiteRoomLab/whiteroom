with Core.Decisions;
with Core.Failures;
with Core.Headers;
with Core.Lists;
with Core.Records;
with System.Storage_Elements;

package body Core.C_API.Decide with SPARK_Mode => Off is
   use Core.Decisions;
   use System.Storage_Elements;
   use type C.size_t;
   use type System.Address;
   use type Failures.I64;

   Empty      : constant Bytes (0 .. -1) := [others => 0];
   Empty_List : constant Lists.Seg_List (0 .. -1) := [others => (Gen => 0, Index => 0)];

   Zero_Failure : constant C_Failure :=
     (Kind => 0, Code => 0, Args => [others => 0], Span_Off => [others => 0], Span_Len => [others => 0],
      File_Offset => 0);

   Zero_Event : constant C_Decide_Event :=
     (Kind      => 0,
      Head_Read => 0,
      Version   => 0,
      Typ       => 0,
      Crc       => 0,
      Ckp       => 0,
      Path      => 0,
      Reserved  => 0,
      Gen       => 0,
      Seg       => 0,
      Read_To   => 0,
      First_Seq => 0,
      Salt      => 0,
      Seq       => 0,
      Part      => 0,
      Ends      => (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0),
      Records   => 0,
      Remove    => 0,
      Pos       => 0,
      Frame_Len => 0,
      Body_Len  => 0,
      Cut       => 0,
      Fail      => Zero_Failure);

   Check_Word : constant := Context_Words - 1;

   --  The words that Go does not look at: a field of the context in each, then zeros, then the check. Words 5 and 12
   --  and the bits 2 to 4 of word 6 are zero too: they held the state of a scan that a head bounded, and the end of
   --  the records of the bytes (always their length).
   Used_Words : constant := 35;

   Seed : constant U64 := 16#CBF2_9CE4_8422_2325#;

   function Mix (H : U64; V : U64) return U64
   is ((H xor V) * 16#0000_0100_0000_01B3#);

   function Flag (B : Boolean) return Unsigned_64
   is (if B then 1 else 0);

   function Pack (Off : Offset) return Unsigned_64
   is (Unsigned_64 (Off));

   function Pack_Signed (V : I64) return Unsigned_64;

   function Pack_Signed (V : I64) return Unsigned_64 is
   begin
      if V < 0 then
         return Unsigned_64'Last - Unsigned_64 (-(V + 1));
      end if;
      return Unsigned_64 (V);
   end Pack_Signed;

   --  The inputs, as Go passes them with every call. False if one is not valid.
   function Read_Inputs (P : System.Address; Ck : System.Address; Inp : out Inputs) return Boolean;

   function Read_Inputs (P : System.Address; Ck : System.Address; Inp : out Inputs) return Boolean is
   begin
      Inp := (P => (Current => 1, Max_Body => 9), Has_Ck => False, Ck => Headers.Null_Ckp);
      if P = System.Null_Address then
         return False;
      end if;
      declare
         In_P : constant C_Params with Import, Address => P;
      begin
         Inp.P := (Current => U32 (In_P.Current), Max_Body => U32 (In_P.Max_Body));
      end;
      if Ck /= System.Null_Address then
         declare
            In_K : constant C_Ckp_Header with Import, Address => Ck;
         begin
            Inp.Has_Ck := True;
            Inp.Ck :=
              (Version  => U32 (In_K.Version),
               Rec_Crc  => U32 (In_K.Rec_Crc),
               Gen      => U64 (In_K.Gen),
               Seq      => U64 (In_K.Seq),
               Seg      => U64 (In_K.Seg),
               Off      => U64 (In_K.Off),
               Body_Len => U64 (In_K.Body_Len),
               Body_Crc => U32 (In_K.Body_Crc));
         end;
      end if;
      return Valid_Inputs (Inp);
   end Read_Inputs;

   --  A number that identifies the inputs and the list, so that a context is used only with those it was made for,
   --  and whether the list is Lists.Sorted: both in one pass, as every call makes them.
   procedure Seal (Inp : Inputs; Segs : Lists.Seg_List; Print : out U64; Sorted : out Boolean);

   procedure Seal (Inp : Inputs; Segs : Lists.Seg_List; Print : out U64; Sorted : out Boolean) is
      H : U64 := Seed;
   begin
      Sorted := Segs'First = 0 and then Segs'Last < Lists.Max_List;
      H := Mix (H, U64 (Inp.P.Current));
      H := Mix (H, U64 (Inp.P.Max_Body));
      H := Mix (H, (if Inp.Has_Ck then 1 else 0));
      if Inp.Has_Ck then
         H := Mix (H, Inp.Ck.Gen);
         H := Mix (H, Inp.Ck.Seq);
         H := Mix (H, Inp.Ck.Seg);
         H := Mix (H, Inp.Ck.Off);
         H := Mix (H, U64 (Inp.Ck.Rec_Crc));
      end if;
      H := Mix (H, U64 (Segs'Length));
      for I in Segs'Range loop
         exit when not Sorted;
         H := Mix (H, Segs (I).Gen);
         H := Mix (H, Segs (I).Index);
         Sorted :=
           Segs (I).Gen >= 1
           and then Segs (I).Index >= 1
           and then (I = 0 or else Lists.Less (Segs (I - 1), Segs (I)));
      end loop;
      Print := H;
   end Seal;

   procedure To_Words (C : Context; Print : U64; W : out C_Words);

   procedure To_Words (C : Context; Print : U64; W : out C_Words) is
      H : U64 := Print;
   begin
      W := [others => 0];
      W (0) := Unsigned_64 (Phase_Kind'Pos (C.Phase));
      W (1) := Pack (C.Hi);
      W (2) := Unsigned_64 (C.Gen);
      W (3) := Pack (C.Lo);
      W (4) := Pack (C.Count);
      W (6) :=
        Flag (C.Ours)
        + 2 * Flag (C.Via_Ck)
        + 32 * Flag (C.Stopped)
        + 64 * Flag (C.Q.Base);
      W (7) := Pack (C.Scan_Cnt);
      W (8) := Pack (C.I);
      W (9) := Pack (C.Blen);
      W (10) := Pack_Signed (C.Ask_Max);
      W (11) := Pack (C.Off);
      W (13) := Unsigned_64 (C.Version);
      W (14) := Unsigned_64 (C.First_Seq);
      W (15) := Unsigned_64 (C.Salt);
      W (16) := Unsigned_64 (C.Seg_Recs);
      W (17) := Unsigned_64 (C.Total);
      W (18) := Unsigned_64 (C.Q.Gen);
      W (19) := Unsigned_64 (C.Q.Seq);
      W (20) := Unsigned_64 (C.Q.Part);
      W (21) := Unsigned_64 (C.St_Seq);
      W (22) := Unsigned_64 (C.St_Seg);
      W (23) := Pack (C.St_End);
      W (24) := Unsigned_64 (C.St_Crc);
      W (25) := Pack_Signed (C.Cut);
      W (26) := Unsigned_64 (C.Remove);
      W (27) := Unsigned_64 (C.Last_Seg);
      W (28) := Pack (C.Last_End);
      W (29) := Unsigned_64 (Ckp_Status'Pos (C.Ck_Stat));
      W (30) := Pack (C.Pend_Off);
      W (31) := Pack (C.Pend_Len);
      W (32) := Pack (C.Pend_Body);
      W (33) := Unsigned_64 (C.Pend_Crc);
      W (34) := Pack (C.Ck_Idx);
      for I in 0 .. Check_Word - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      W (Check_Word) := Unsigned_64 (H);
   end To_Words;

   --  False if a word is out of its range, or the check does not match what was written for these inputs.
   function Of_Words (W : C_Words; Print : U64; C : out Context) return Boolean;

   function Of_Words (W : C_Words; Print : U64; C : out Context) return Boolean is
      H  : U64 := Print;
      Ok : Boolean := True;

      function Off_Of (V : Unsigned_64) return Offset;
      function Sig_Of (V : Unsigned_64) return I64;
      function U32_Of (V : Unsigned_64) return U32;

      function Off_Of (V : Unsigned_64) return Offset is
      begin
         if V > Max_Len then
            Ok := False;
            return 0;
         end if;
         return Offset (V);
      end Off_Of;

      function Sig_Of (V : Unsigned_64) return I64 is
      begin
         if V = Unsigned_64'Last then
            return -1;
         elsif V > Max_Len then
            Ok := False;
            return -1;
         end if;
         return I64 (V);
      end Sig_Of;

      function U32_Of (V : Unsigned_64) return U32 is
      begin
         if V > Unsigned_64 (U32'Last) then
            Ok := False;
            return 0;
         end if;
         return U32 (V);
      end U32_Of;
   begin
      Begin_Decision (C, 0);
      for I in 0 .. Check_Word - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      if Unsigned_64 (H) /= W (Check_Word) then
         return False;
      end if;
      for I in Used_Words .. Check_Word - 1 loop
         if W (I) /= 0 then
            return False;
         end if;
      end loop;
      if W (0) > Unsigned_64 (Phase_Kind'Pos (Phase_Kind'Last))
        or else W (5) /= 0
        or else W (12) /= 0
        or else W (6) >= 128
        or else (W (6) / 4) mod 8 /= 0
        or else W (29) > Unsigned_64 (Ckp_Status'Pos (Ckp_Status'Last))
      then
         return False;
      end if;
      C.Phase := Phase_Kind'Val (W (0));
      C.Hi := Off_Of (W (1));
      C.Gen := U64 (W (2));
      C.Lo := Off_Of (W (3));
      C.Count := Off_Of (W (4));
      C.Ours := (W (6) / 1) mod 2 = 1;
      C.Via_Ck := (W (6) / 2) mod 2 = 1;
      C.Stopped := (W (6) / 32) mod 2 = 1;
      C.Scan_Cnt := Off_Of (W (7));
      C.I := Off_Of (W (8));
      C.Blen := Off_Of (W (9));
      C.Ask_Max := Sig_Of (W (10));
      C.Off := Off_Of (W (11));
      C.Version := U32_Of (W (13));
      C.First_Seq := U64 (W (14));
      C.Salt := U64 (W (15));
      C.Seg_Recs := U64 (W (16));
      C.Total := U64 (W (17));
      C.Q := (Gen => U64 (W (18)), Seq => U64 (W (19)), Base => (W (6) / 64) mod 2 = 1, Part => U64 (W (20)));
      C.St_Seq := U64 (W (21));
      C.St_Seg := U64 (W (22));
      C.St_End := Off_Of (W (23));
      C.St_Crc := U32_Of (W (24));
      C.Cut := Sig_Of (W (25));
      C.Remove := U64 (W (26));
      C.Last_Seg := U64 (W (27));
      C.Last_End := Off_Of (W (28));
      C.Ck_Stat := Ckp_Status'Val (W (29));
      C.Pend_Off := Off_Of (W (30));
      C.Pend_Len := Off_Of (W (31));
      C.Pend_Body := Off_Of (W (32));
      C.Pend_Crc := U32_Of (W (33));
      C.Ck_Idx := Off_Of (W (34));
      return Ok;
   end Of_Words;

   procedure Store_Event (Out_Addr : System.Address; E : Event);

   procedure Store_Event (Out_Addr : System.Address; E : Event) is
      Out_E : C_Decide_Event with Import, Address => Out_Addr;
   begin
      Out_E :=
        (Kind      => Unsigned_32 (Event_Kind'Pos (E.Kind)),
         Head_Read => Unsigned_32 (Flag (E.Head_Read)),
         Version   => Unsigned_32 (E.Version),
         Typ       => Unsigned_32 (E.Typ),
         Crc       => Unsigned_32 (E.Crc),
         Ckp       => Unsigned_32 (Ckp_Status'Pos (E.Ck)),
         Path      => Unsigned_32 (Path_Kind'Pos (E.Path)),
         Reserved  => 0,
         Gen       => Unsigned_64 (E.Gen),
         Seg       => Unsigned_64 (E.Seg),
         Read_To   => Integer_64 (E.Read_To),
         First_Seq => Unsigned_64 (E.First_Seq),
         Salt      => Unsigned_64 (E.Salt),
         Seq       => Unsigned_64 (E.Seq),
         Part      => Unsigned_64 (E.Part),
         Ends      =>
           (Parts      => Unsigned_64 (E.Ends.Parts),
            Keys       => Unsigned_64 (E.Ends.Keys),
            Objects    => Unsigned_64 (E.Ends.Objects),
            Events     => Unsigned_64 (E.Ends.Events),
            Next_Event => Unsigned_64 (E.Ends.Next_Event)),
         Records   => Unsigned_64 (E.Records),
         Remove    => Unsigned_64 (E.Remove),
         Pos       => Integer_64 (E.Pos),
         Frame_Len => Integer_64 (E.Frame_Len),
         Body_Len  => Integer_64 (E.Body_Len),
         Cut       => Integer_64 (E.Cut),
         Fail      =>
           (Kind        => Unsigned_32 (Failures.Failure_Kind'Pos (E.Fail.Kind)),
            Code        => Unsigned_32 (Failures.Reason'Pos (E.Fail.Code)),
            Args        =>
              [Unsigned_64 (E.Fail.Args (1)),
               Unsigned_64 (E.Fail.Args (2)),
               Unsigned_64 (E.Fail.Args (3)),
               Unsigned_64 (E.Fail.Args (4))],
            Span_Off    => [Unsigned_64 (E.Fail.Span_Off (1)), Unsigned_64 (E.Fail.Span_Off (2))],
            Span_Len    => [Unsigned_64 (E.Fail.Span_Len (1)), Unsigned_64 (E.Fail.Span_Len (2))],
            File_Offset => Integer_64 (E.Fail.File_Offset)));
   end Store_Event;

   procedure Clear_Event (Out_Addr : System.Address);

   procedure Clear_Event (Out_Addr : System.Address) is
      Out_E : C_Decide_Event with Import, Address => Out_Addr;
   begin
      Out_E := Zero_Event;
   end Clear_Event;

   Got_Bytes    : constant C.size_t := C.size_t'Size / System.Storage_Unit;
   Decide_Bytes : constant C.size_t := C_Decide'Size / System.Storage_Unit;
   Event_Bytes  : constant C.size_t := C_Decide_Event'Size / System.Storage_Unit;
   Op_Bytes     : constant C.size_t := C_Op'Size / System.Storage_Unit;
   Seg_Bytes    : constant C.size_t := Lists.Seg_Name'Size / System.Storage_Unit;

   --  Whether the descriptors share a byte with anything else that the call reads or writes (the proof of Parse_Ops
   --  has the bytes of the body and the descriptors apart). Cap and N are in their limits, Len is at most Max_Len.
   function Ops_Clash
     (Ops  : System.Address;
      Cap  : C.size_t;
      D    : System.Address;
      P    : System.Address;
      Ck   : System.Address;
      Segs : System.Address;
      B    : System.Address;
      Ev   : System.Address;
      Got  : System.Address;
      N    : C.size_t;
      Len  : C.size_t)
      return Boolean;

   function Ops_Clash
     (Ops  : System.Address;
      Cap  : C.size_t;
      D    : System.Address;
      P    : System.Address;
      Ck   : System.Address;
      Segs : System.Address;
      B    : System.Address;
      Ev   : System.Address;
      Got  : System.Address;
      N    : C.size_t;
      Len  : C.size_t)
      return Boolean
   is
      Ops_Len : constant C.size_t := Cap * Op_Bytes;

      function Hit (A : System.Address; AL : C.size_t) return Boolean
      is (A /= System.Null_Address and then Overlap (Ops, Ops_Len, A, AL));
   begin
      return
        Cap > 0
        and then (Hit (D, Decide_Bytes)
                  or else Hit (P, C_Params'Size / System.Storage_Unit)
                  or else Hit (Ck, C_Ckp_Header'Size / System.Storage_Unit)
                  or else Hit (Segs, N * Seg_Bytes)
                  or else Hit (B, Len)
                  or else Hit (Ev, Event_Bytes)
                  or else Hit (Got, Got_Bytes));
   end Ops_Clash;

   --  Whether the count shares a byte with anything else that the call reads or writes. A stretch whose length is over
   --  its limit counts as empty: the call is refused without reading it.
   function Got_Clash
     (Got  : System.Address;
      D    : System.Address;
      P    : System.Address;
      Ck   : System.Address;
      Segs : System.Address;
      N    : C.size_t;
      B    : System.Address;
      Len  : C.size_t;
      Ev   : System.Address;
      Ops  : System.Address;
      Cap  : C.size_t)
      return Boolean;

   function Got_Clash
     (Got  : System.Address;
      D    : System.Address;
      P    : System.Address;
      Ck   : System.Address;
      Segs : System.Address;
      N    : C.size_t;
      B    : System.Address;
      Len  : C.size_t;
      Ev   : System.Address;
      Ops  : System.Address;
      Cap  : C.size_t)
      return Boolean
   is
      function Hit (A : System.Address; AL : C.size_t) return Boolean
      is (A /= System.Null_Address and then Overlap (Got, Got_Bytes, A, AL));
   begin
      return
        Got /= System.Null_Address
        and then (Hit (D, Decide_Bytes)
                  or else Hit (P, C_Params'Size / System.Storage_Unit)
                  or else Hit (Ck, C_Ckp_Header'Size / System.Storage_Unit)
                  or else Hit (Segs, (if N <= Lists.Max_List then N * Seg_Bytes else 0))
                  or else Hit (B, (if Len <= Max_Len then Len else 0))
                  or else Hit (Ev, Event_Bytes)
                  or else Hit (Ops, (if Cap <= Max_Batch then Cap * Op_Bytes else 0)));
   end Got_Clash;

   --  The next event, and, if it asks for a body, the event after the parse of that body, which the core makes on the
   --  bytes of the frame (the glue, which the proof does not cover, hands over the bytes of the pending frame). The
   --  parse is Records.Parse_Ops: it reads the body once, and writes the descriptors of its first Cap ops at Ops (Go's
   --  memory); Count is the number of ops, which may be more.
   procedure Run
     (Ctx    : in out Context;
      Inp    : Inputs;
      List   : Lists.Seg_List;
      Buf    : Bytes;
      Base   : System.Address;
      Absent : Boolean;
      Ops    : System.Address;
      Cap    : C.size_t;
      Count  : out U64;
      Ev     : out Event);

   procedure Run
     (Ctx    : in out Context;
      Inp    : Inputs;
      List   : Lists.Seg_List;
      Buf    : Bytes;
      Base   : System.Address;
      Absent : Boolean;
      Ops    : System.Address;
      Cap    : C.size_t;
      Count  : out U64;
      Ev     : out Event)
   is
      Info : Records.Body_Info := Records.Null_Info;
      Fa   : Failures.Failure := Failures.No_Failure;
   begin
      Count := 0;
      Next (Ctx, Inp, List, Buf, Absent, Ev);
      if Ev.Kind = Ev_Need_Body then
         declare
            At_Addr : constant System.Address := Base + Storage_Offset (Ctx.Pend_Off + 8);
            Bdy     : constant Bytes (0 .. Ctx.Pend_Body - 1) with Import, Address => At_Addr;
         begin
            if Cap = 0 then
               declare
                  No_Ops : Records.Desc_Array (0 .. -1) := [others => Records.Null_Desc];
               begin
                  Records.Parse_Ops (Bdy, Info, Fa, No_Ops, Count);
               end;
            else
               declare
                  Arr : Records.Desc_Array (0 .. Offset (Cap) - 1) with Import, Address => Ops;
               begin
                  Records.Parse_Ops (Bdy, Info, Fa, Arr, Count);
               end;
            end if;
         end;
         Next_Body (Ctx, Inp, List, Buf, Info, Fa, Ev);
      end if;
   end Run;

   --  What the context is made for: the checks that every call makes of what it is given. The list is overlaid on
   --  Go's memory, which holds records of two 64-bit numbers.
   function Decide_Begin
     (D    : System.Address;
      P    : System.Address;
      Ck   : System.Address;
      Segs : System.Address;
      N    : C.size_t)
      return C.int
   is
      Inp    : Inputs;
      Ctx    : Context;
      Print  : U64;
      Sorted : Boolean;
   begin
      if D = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_D : C_Decide with Import, Address => D;
      begin
         Out_D.W := [others => 0];
      end;
      if N > Lists.Max_List
        or else (N > 0 and then Segs = System.Null_Address)
        or else not Read_Inputs (P, Ck, Inp)
      then
         return Status_Bad_Call;
      end if;
      declare
         Out_D : C_Decide with Import, Address => D;
      begin
         if N = 0 then
            Begin_Decision (Ctx, 0);
            Seal (Inp, Empty_List, Print, Sorted);
            To_Words (Ctx, Print, Out_D.W);
            return Status_OK;
         end if;
         declare
            List : constant Lists.Seg_List (0 .. Offset (N) - 1) with Import, Address => Segs;
         begin
            Seal (Inp, List, Print, Sorted);
            if not Sorted then
               return Status_Bad_Call;
            end if;
            Begin_Decision (Ctx, Offset (N));
            To_Words (Ctx, Print, Out_D.W);
            return Status_OK;
         end;
      end;
   end Decide_Begin;

   --  Whether the bytes are those that the last Ev_Read asked for (or the same as the last call, in the phases that go
   --  on in them), and a context that is valid with them.
   function Bytes_Ok (Ctx : Context; Len : C.size_t; Absent : Boolean) return Boolean;

   function Bytes_Ok (Ctx : Context; Len : C.size_t; Absent : Boolean) return Boolean is
   begin
      case Ctx.Phase is
         when Ph_Seg_Read | Ph_Ck_Read | Ph_First_Read =>
            if Ctx.Ask_Max >= 0 and then Len > C.size_t (Ctx.Ask_Max) then
               return False;
            end if;
            return not Absent or else (Ctx.Phase = Ph_First_Read and then Len = 0);

         when others =>
            return not Absent;
      end case;
   end Bytes_Ok;

   function Decide_Next
     (D      : System.Address;
      P      : System.Address;
      Ck     : System.Address;
      Segs   : System.Address;
      N      : C.size_t;
      B      : System.Address;
      Len    : C.size_t;
      Absent : C.int;
      Ev     : System.Address;
      Ops    : System.Address;
      Cap    : C.size_t;
      Got    : System.Address)
      return C.int
   is
      Inp    : Inputs;
      Ctx    : Context;
      Out_Ev : Event := Null_Event;
      Clash  : constant Boolean := Got_Clash (Got, D, P, Ck, Segs, N, B, Len, Ev, Ops, Cap);
   begin
      if Ev /= System.Null_Address then
         Clear_Event (Ev);
      end if;
      if Got /= System.Null_Address and then not Clash then
         declare
            Out_G : C.size_t with Import, Address => Got;
         begin
            Out_G := 0;
         end;
      end if;
      if Ev = System.Null_Address
        or else Got = System.Null_Address
        or else D = System.Null_Address
        or else Clash
        or else Cap > Max_Batch
        or else (Cap > 0 and then Ops = System.Null_Address)
        or else N > Lists.Max_List
        or else (N > 0 and then Segs = System.Null_Address)
        or else Len > Max_Len
        or else (Len > 0 and then B = System.Null_Address)
        or else Ops_Clash (Ops, Cap, D, P, Ck, Segs, B, Ev, Got, N, Len)
        or else (Absent /= 0 and then Absent /= 1)
        or else not Read_Inputs (P, Ck, Inp)
      then
         return Status_Bad_Call;
      end if;
      declare
         In_D  : constant C_Decide with Import, Address => D;
         Nw    : C_Words;
         Count : U64 := 0;

         procedure Go (List : Lists.Seg_List; Buf : Bytes; Base : System.Address; Status : out C.int);

         procedure Go (List : Lists.Seg_List; Buf : Bytes; Base : System.Address; Status : out C.int) is
            Print  : U64;
            Sorted : Boolean;
         begin
            Status := Status_Bad_Call;
            Seal (Inp, List, Print, Sorted);
            if not Sorted
              or else not Of_Words (In_D.W, Print, Ctx)
              or else not Bytes_Ok (Ctx, Len, Absent = 1)
              or else Ctx.Phase = Ph_Ck_Body
              or else Ctx.Phase = Ph_Rec_Body
              or else Ctx.Phase = Ph_Finished
              or else not Env_Ok (Inp, List)
              or else not Valid_Ctx (Ctx, Inp, List'Length, Offset (Len))
            then
               return;
            end if;
            Run (Ctx, Inp, List, Buf, Base, Absent = 1, Ops, Cap, Count, Out_Ev);
            if Out_Ev.Kind = Ev_None or else Out_Ev.Kind = Ev_Need_Body then
               return;
            end if;
            To_Words (Ctx, Print, Nw);
            Status := Status_OK;
         end Go;

         Status : C.int;
      begin
         if N = 0 and then Len = 0 then
            Go (Empty_List, Empty, System.Null_Address, Status);
         elsif N = 0 then
            declare
               Buf : constant Bytes (0 .. Offset (Len) - 1) with Import, Address => B;
            begin
               Go (Empty_List, Buf, B, Status);
            end;
         elsif Len = 0 then
            declare
               List : constant Lists.Seg_List (0 .. Offset (N) - 1) with Import, Address => Segs;
            begin
               Go (List, Empty, System.Null_Address, Status);
            end;
         else
            declare
               List : constant Lists.Seg_List (0 .. Offset (N) - 1) with Import, Address => Segs;
               Buf  : constant Bytes (0 .. Offset (Len) - 1) with Import, Address => B;
            begin
               Go (List, Buf, B, Status);
            end;
         end if;
         if Status /= Status_OK then
            return Status_Bad_Call;
         end if;
         declare
            Out_D : C_Decide with Import, Address => D;
            Out_G : C.size_t with Import, Address => Got;
         begin
            Out_D.W := Nw;
            Out_G := (if Out_Ev.Kind = Ev_Record then C.size_t (Count) else 0);
         end;
         Store_Event (Ev, Out_Ev);
         return Status_OK;
      end;
   end Decide_Next;

   function Abi_Size (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 14 =>
            return Unsigned_64 (Lists.Seg_Name'Size / System.Storage_Unit);

         when 15 =>
            return Unsigned_64 (C_Decide'Size / System.Storage_Unit);

         when 16 =>
            return Unsigned_64 (C_Decide_Event'Size / System.Storage_Unit);

         when others =>
            return 0;
      end case;
   end Abi_Size;
end Core.C_API.Decide;
