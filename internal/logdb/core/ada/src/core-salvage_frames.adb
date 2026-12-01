package body Core.Salvage_Frames with SPARK_Mode is
   procedure Read_Frame
     (B        : Bytes;
      Pos      : Offset;
      Salt     : U64;
      P        : Params;
      Body_Len : out U32;
      N        : out Offset;
      Pad      : out Offset;
      F        : out Failures.Failure)
   is
      L  : U32;
      LO : Offset;
   begin
      Body_Len := 0;
      N := 0;
      Pad := 0;
      F := Failures.No_Failure;
      if not Fits (B, Pos, 8) then
         F := Failures.Corruption (Failures.Truncated_Record);
         return;
      end if;
      L := Get32 (B, Pos);
      Frames.Lemma_Len_At (B, Pos);
      LO := Frames.Len_At (B, Pos);
      if L < Frames.Min_Body or else L > P.Max_Body then
         F := Failures.Corruption (Failures.Bad_Record_Length, U64 (L));
         return;
      end if;
      Body_Len := L;
      N := Frames.Frame_Len (LO);
      if not Fits (B, Pos, N) then
         F := Failures.Corruption (Failures.Truncated_Record);
         return;
      end if;
      if Get32 (B, Pos + 4) /= Frames.Frame_Crc (Salt, L, B (Pos + 8 .. Pos + 7 + LO)) then
         F := Failures.Corruption (Failures.Bad_Record_CRC);
         return;
      end if;
      for J in Pos + 8 + LO .. Pos + N - 1 loop
         pragma Loop_Invariant (for all K in Pos + 8 + LO .. J - 1 => B (K) = 0);
         if B (J) /= 0 then
            Pad := N - 8 - LO;
            F := Failures.Corruption (Failures.Nonzero_Padding);
            return;
         end if;
      end loop;
   end Read_Frame;

   procedure Read_Head_At (S : Bytes; Info : out Body_Info; F : out Failures.Failure)
   with
     Pre  => S'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = (Start_Ok (S) and then Head_Ok_At (S))
       and then (if F.Kind = Failures.Ok then Info = Info_At (S) else Info = Null_Info);

   procedure Read_Head_At (S : Bytes; Info : out Body_Info; F : out Failures.Failure) is
      Base                   : Offset;
      Typ                    : Byte;
      Seq                    : U64;
      V1, V2, V3, V4, V5, Cn : U64;
      P1, P2, P3, P4, P5     : Offset;
      Why                    : Failures.Reason;
   begin
      Info := Null_Info;
      F := Failures.No_Failure;
      if S'Length < Min_Body then
         F := Failures.Corruption (Failures.Truncated_Body);
         return;
      end if;
      Base := S'First;
      Typ := S (Base);
      Seq := Get64 (S, Base + 1);
      case Typ is
         when Typ_Commit   =>
            Read_Uv (S, Base + Min_Body, Failures.Truncated_Op, Cn, P1, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Info := (Typ => Typ_Commit, Seq => Seq, Part => 0, Ends => Null_Counts, Op_Count => Cn, Ops_First => P1);

         when Typ_Base     =>
            Read_Uv (S, Base + Min_Body, Failures.Truncated_Body, V1, P1, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (S, P1, Failures.Truncated_Op, Cn, P2, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Info := (Typ => Typ_Base, Seq => Seq, Part => V1, Ends => Null_Counts, Op_Count => Cn, Ops_First => P2);

         when Typ_Base_End =>
            Read_Uv (S, Base + Min_Body, Failures.Truncated_Body, V1, P1, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (S, P1, Failures.Truncated_Body, V2, P2, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (S, P2, Failures.Truncated_Body, V3, P3, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (S, P3, Failures.Truncated_Body, V4, P4, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (S, P4, Failures.Truncated_Body, V5, P5, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            if P5 /= S'Last + 1 then
               F := Failures.Corruption (Failures.Trailing_Bytes);
               return;
            end if;
            Info :=
              (Typ       => Typ_Base_End,
               Seq       => Seq,
               Part      => 0,
               Ends      => (Parts => V1, Keys => V2, Objects => V3, Events => V4, Next_Event => V5),
               Op_Count  => 0,
               Ops_First => S'Last + 1);

         when others       =>
            F := Failures.Corruption (Failures.Unknown_Record_Type, U64 (Typ));
      end case;
   end Read_Head_At;

   procedure Read_Record
     (S       : Bytes;
      Use_Ck  : Boolean;
      Ck_Seq  : U64;
      Last_Ev : U64;
      Info    : out Body_Info;
      Ev      : out Ev_State;
      F       : out Failures.Failure)
   is
      Chk  : Boolean;
      Left : U64;
      P    : Offset;
      O    : Op;
      Next : Offset;
      Why  : Failures.Reason;
      A1   : U64;
   begin
      Ev := Ev_Start (Last_Ev);
      Read_Head_At (S, Info, F);
      if F.Kind /= Failures.Ok or else Info.Typ = Typ_Base_End then
         return;
      end if;
      Chk := Checked (Use_Ck, Ck_Seq, Info.Seq);
      Left := Info.Op_Count;
      P := Info.Ops_First;
      while Left > 0 loop
         pragma Loop_Invariant (In_Buf (S, P));
         pragma Loop_Invariant (Walk (S, P, Left) = Walk (S, Info.Ops_First, Info.Op_Count));
         pragma Loop_Invariant
           (if Chk
            then
              Events_Ok (S, Info.Ops_First, Info.Op_Count, Last_Ev, Info.Typ, Info.Seq)
              = (Ev.Why = Failures.None and then Events_Ok (S, P, Left, Ev.Last, Info.Typ, Info.Seq))
            else Ev.Why = Failures.None);
         pragma Loop_Variant (Decreases => Left);
         Read_Op (S, P, O, Next, Why, A1);
         if Why /= Failures.None then
            Info := Null_Info;
            Ev := Ev_Start (Last_Ev);
            F := Failures.Corruption (Why, A1);
            return;
         end if;
         Ev := Ev_Step (Ev, O, Chk, Info.Typ, Info.Seq);
         P := Next;
         Left := Left - 1;
      end loop;
      if P /= S'Last + 1 then
         Info := Null_Info;
         Ev := Ev_Start (Last_Ev);
         F := Failures.Corruption (Failures.Trailing_Bytes);
      end if;
   end Read_Record;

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
   is
      Bl   : U32;
      N    : Offset;
      Pad  : Offset;
      F    : Failures.Failure;
      Info : Body_Info;
      Ev   : Ev_State;
      F2   : Failures.Failure;
      Fol  : Salvage_Seq.Follow_Result;
   begin
      R := Null_Probe;
      Read_Frame (B, Pos, Salt, P, Bl, N, Pad, F);
      R.N := N;
      R.Body_Len := Bl;
      if F.Kind = Failures.Corrupt and then F.Code /= Failures.Nonzero_Padding then
         --  The failures of Read_Frame other than the padding are those that a crash can leave.
         R.Torn := True;
         R.Why := F;
         return;
      end if;
      R.Frame_Ok := True;
      R.Pad := Pad;
      R.Crc := Get32 (B, Pos + 4);
      declare
         LO : constant Offset := Frames.Len_At (B, Pos);
      begin
         Read_Record (B (Pos + 8 .. Pos + 7 + LO), Use_Ck, Ck_Seq, Last_Ev, Info, Ev, F2);
         if F2.Kind /= Failures.Ok then
            R.Why := F2;
            return;
         end if;
         R.Info := Info;
         R.Ev := Ev;
         Fol := Salvage_Seq.Follow (Q, Info.Typ, Info.Seq, Info.Part, Info.Ends.Parts);
         R.Fol := Fol;
         if Fol.Why /= Failures.None then
            R.Why := Failures.Corruption (Fol.Why, Fol.A1, Fol.A2);
            return;
         end if;
         if Checked (Use_Ck, Ck_Seq, Info.Seq) and then Ev.Why /= Failures.None then
            R.Why := Failures.Corruption (Ev.Why, Ev.A1, Ev.A2);
            return;
         end if;
         R.Accepted := True;
         R.Why := Failures.No_Failure;
      end;
   end Probe;

   procedure Read_Whole (B : Bytes; Pos : Offset; Salt : U64; P : Params; W : out Whole_Result) is
      F  : Failures.Failure;
      F2 : Failures.Failure;
   begin
      W :=
        (Frame_Ok => False,
         Rec_Ok   => False,
         N        => 0,
         Body_Len => 0,
         Pad      => 0,
         Info     => Null_Info,
         Ev       => Ev_Start (0));
      Read_Frame (B, Pos, Salt, P, W.Body_Len, W.N, W.Pad, F);
      W.Frame_Ok := F.Kind = Failures.Ok or else F.Code = Failures.Nonzero_Padding;
      if not W.Frame_Ok then
         return;
      end if;
      declare
         LO : constant Offset := Frames.Len_At (B, Pos);
      begin
         Read_Record (B (Pos + 8 .. Pos + 7 + LO), False, 0, 0, W.Info, W.Ev, F2);
         W.Rec_Ok := F2.Kind = Failures.Ok;
      end;
   end Read_Whole;
end Core.Salvage_Frames;
