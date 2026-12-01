with Core.Uvs;

package body Core.Salvage with SPARK_Mode is
   use type Failures.I64;

   Null_Event : constant Event :=
     (Kind       => Segment_End,
      Off        => 0,
      Len        => 0,
      Pad        => 0,
      Crc        => 0,
      Body_Len   => 0,
      Info       =>
        (Typ       => 0,
         Seq       => 0,
         Part      => 0,
         Ends      => (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0),
         Op_Count  => 0,
         Ops_First => 0),
      Lost       => False,
      Was_Base   => False,
      Lost_First => 0,
      Lost_Last  => 0,
      Ev_Lo      => 0,
      Ev_Hi      => 0,
      Why        =>
        (Kind        => Failures.Ok,
         Code        => Failures.None,
         Args        => [0, 0, 0, 0],
         Span_Off    => [0, 0],
         Span_Len    => [0, 0],
         File_Offset => -1),
      Q          => (Gen => 0, Seq => 0, Base => False, Part => 0),
      Last_Ev    => 0);

   procedure Decode_Header
     (B       : Bytes;
      P       : Params;
      Gen     : U64;
      Index   : U64;
      H       : out Headers.Seg_Header;
      Rescued : out Boolean;
      F       : out Failures.Failure)
   is
      Salt : U64;
      W    : Whole_Result;
   begin
      Rescued := False;
      Headers.Parse_Seg_Header (B, P, Gen, Index, H, F);
      if F.Kind /= Failures.Corrupt or else F.Code /= Failures.Bad_Header_CRC or else not Fits (B, 0, Headers.Seg_Size)
      then
         return;
      end if;
      Salt := Get64 (B, 40);
      Read_Whole (B, Headers.Seg_Size, Salt, P, W);
      if W.Rec_Ok then
         H := (Version => Get32 (B, 8), Gen => Gen, Index => Index, First_Seq => 0, Salt => Salt);
         Rescued := True;
         F := Failures.No_Failure;
      end if;
   end Decode_Header;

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
   is
      H       : Headers.Seg_Header;
      Rescued : Boolean;
      Fh      : Failures.Failure;
      W       : Whole_Result;
   begin
      Use_Ck := True;
      N := 0;
      F := Failures.No_Failure;
      if not Present then
         return;
      end if;
      Decode_Header (B, P, Gen, Seg, H, Rescued, Fh);
      if Fh.Kind = Failures.Version then
         Use_Ck := False;
         F := Fh;
         return;
      elsif Fh.Kind /= Failures.Ok then
         return;
      elsif not Rescued
        and then (H.First_Seq > Seq or else (Off = Headers.Seg_Size and then H.First_Seq /= Seq))
      then
         Use_Ck := False;
         return;
      elsif Uvs.Cap_Of (Off) >= B'Length then
         return;
      end if;
      declare
         At_Off : constant Offset := Uvs.Cap_Of (Off);
      begin
         Read_Whole (B, At_Off, H.Salt, P, W);
         if not W.Frame_Ok then
            return;
         end if;
         pragma Assert (Fits (B, At_Off, 8));
         if Get32 (B, At_Off + 4) /= Rec_Crc then
            Use_Ck := False;
            return;
         elsif not W.Rec_Ok then
            return;
         elsif W.Info.Seq /= Seq
           or else (W.Info.Typ /= Records.Typ_Commit
                    and then (Gen = 1 or else W.Info.Typ /= Records.Typ_Base_End))
         then
            Use_Ck := False;
            return;
         end if;
         N := W.N;
      end;
   end Checkpoint_Fit;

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
   is
      H       : Headers.Seg_Header;
      Rescued : Boolean;
      Fh      : Failures.Failure;
      Zero    : Boolean;
   begin
      Salt := 0;
      First_Seq := 0;
      F := Failures.No_Failure;
      C.Pos := 0;
      C.Len := 0;
      C.Salt := 0;
      C.Last := False;
      C.Check := 0;
      Decode_Header (B, P, C.Q.Gen, Index, H, Rescued, Fh);
      if Fh.Kind = Failures.Version then
         D := Version_Error;
         F := Fh;
         return;
      elsif Fh.Kind = Failures.Corrupt then
         Zero := True;
         for J in Headers.Seg_Size .. B'Last loop
            pragma Loop_Invariant (Zero);
            pragma Loop_Invariant (for all K in Headers.Seg_Size .. J - 1 => B (K) = 0);
            if B (J) /= 0 then
               Zero := False;
               exit;
            end if;
         end loop;
         if Last and then Zero and then (Index > 1 or else C.Q.Base) then
            D := Torn_Segment;
         else
            D := Gap_Whole;
            F := Fh;
         end if;
         return;
      elsif Rescued then
         D := Scan_Rescued;
      elsif Index = 1 and then C.Q.Base and then C.Q.Seq = 0 then
         C.Q.Seq := H.First_Seq;
         D := Scan_First;
      else
         D := Scan;
      end if;
      Salt := H.Salt;
      First_Seq := H.First_Seq;
      C.Salt := H.Salt;
      C.Pos := Headers.Seg_Size;
      C.Len := B'Length;
      C.Last := Last;
      C.Check := Check_Of (C.Len);
   end Segment_Header;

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
   is
      A : Offset := Off + 8;
      R : Probe_Result;
   begin
      At_Pos := 0;
      Found := False;
      while A + 16 <= B'Last loop
         pragma Loop_Invariant (A >= Off + 8 and then (A - Off) mod 8 = 0);
         pragma Loop_Invariant (A <= B'Last + 8);
         pragma Loop_Invariant
           (for all K in Offset range Off + 8 .. A - 1 =>
              (if (K - Off) mod 8 = 0 then not Accepts_At (B, K, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev)));
         if Salvage_Seq.Acceptable (Q, B (A + 8), Get64 (B, A + 9)) then
            Probe (B, A, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev, R);
            if R.Accepted then
               At_Pos := A;
               Found := True;
               return;
            end if;
         else
            pragma Assert (not Accepts_At (B, A, Salt, P, Q, Use_Ck, Ck_Seq, Last_Ev));
         end if;
         A := A + 8;
      end loop;
   end Find_Next;

   procedure Next (B : Bytes; P : Params; C : in out Context; E : out Event) is
      Old   : constant Context := C;
      R     : Probe_Result;
      At_Pos : Offset;
      Found : Boolean;
   begin
      E := Null_Event;
      E.Q := C.Q;
      E.Last_Ev := C.Last_Ev;
      if C.Pos >= C.Len then
         E.Kind := Segment_End;
         return;
      end if;
      Probe (B, C.Pos, C.Salt, P, C.Q, C.Use_Ck, C.Ck_Seq, C.Last_Ev, R);
      if R.Accepted then
         E.Kind := Record_Found;
         E.Off := C.Pos;
         E.Len := R.N;
         E.Pad := R.Pad;
         E.Crc := R.Crc;
         E.Body_Len := R.Body_Len;
         E.Info := R.Info;
         E.Lost := R.Fol.Lost;
         E.Was_Base := C.Q.Base;
         E.Lost_First := Salvage_Seq.Lost_First (C.Q);
         E.Lost_Last := Salvage_Seq.Lost_Last (R.Info.Typ, R.Info.Seq);
         E.Ev_Lo := R.Ev.Lo;
         E.Ev_Hi := R.Ev.Hi;
         C.Pos := C.Pos + R.N;
         C.Q := Salvage_Seq.Advance (C.Q, R.Info.Typ, R.Info.Seq, R.Info.Part);
         if R.Ev.Hi /= 0 then
            C.Last_Ev := R.Ev.Hi;
         end if;
         E.Q := C.Q;
         E.Last_Ev := C.Last_Ev;
         return;
      end if;
      E.Off := C.Pos;
      E.Why := R.Why;
      Find_Next (B, C.Pos, C.Salt, P, C.Q, C.Use_Ck, C.Ck_Seq, C.Last_Ev, At_Pos, Found);
      if Found then
         E.Kind := Gap;
         E.Len := At_Pos - C.Pos;
         C.Pos := At_Pos;
      elsif C.Last and then R.Torn and then not Own_Lost (C) then
         E.Kind := Torn;
         C.Pos := C.Len;
      else
         E.Kind := Gap_To_End;
         E.Len := C.Len - C.Pos;
         C.Pos := C.Len;
      end if;
      pragma Assert (Old.Q = C.Q);
   end Next;
end Core.Salvage;
