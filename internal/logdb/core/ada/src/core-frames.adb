package body Core.Frames with SPARK_Mode is
   function Len_At (B : Bytes; Pos : Offset) return Offset
   is (Offset (Get32 (B, Pos)));

   procedure Lemma_Len_At (B : Bytes; Pos : Offset) is
   begin
      null;
   end Lemma_Len_At;

   procedure Parse_Frame
     (B        : Bytes;
      Pos      : Offset;
      Salt     : U64;
      P        : Params;
      Body_Len : out U32;
      N        : out Offset;
      F        : out Failures.Failure)
   is
      L  : U32;
      LO : Offset;
   begin
      Body_Len := 0;
      N := 0;
      F := Failures.No_Failure;
      if not Fits (B, Pos, 8) then
         F := Failures.Corruption (Failures.Truncated_Record);
         pragma Assert (not Crc_Good (B, Pos, Salt, P));
         return;
      end if;
      L := Get32 (B, Pos);
      Lemma_Len_At (B, Pos);
      LO := Len_At (B, Pos);
      if L < Min_Body or else L > P.Max_Body then
         F := Failures.Corruption (Failures.Bad_Record_Length, U64 (L));
         pragma Assert (not Crc_Good (B, Pos, Salt, P));
         return;
      end if;
      Body_Len := L;
      N := Frame_Len (LO);
      if not Fits (B, Pos, N) then
         F := Failures.Corruption (Failures.Truncated_Record);
         pragma Assert (not Crc_Good (B, Pos, Salt, P));
         return;
      end if;
      if Get32 (B, Pos + 4) /= Frame_Crc (Salt, L, B (Pos + 8 .. Pos + 7 + LO)) then
         F := Failures.Corruption (Failures.Bad_Record_CRC);
         pragma Assert (not Crc_Good (B, Pos, Salt, P));
         return;
      end if;
      for J in Pos + 8 + LO .. Pos + N - 1 loop
         pragma Loop_Invariant (for all K in Pos + 8 + LO .. J - 1 => B (K) = 0);
         pragma Loop_Invariant (F.Kind = Failures.Ok and then F.Code = Failures.None and then F.File_Offset = -1);
         if B (J) /= 0 then
            F := Failures.Corruption (Failures.Nonzero_Padding);
            pragma Assert (Crc_Good (B, Pos, Salt, P));
            pragma Assert (not Valid_Frame (B, Pos, Salt, P));
            return;
         end if;
      end loop;
      pragma Assert (Crc_Good (B, Pos, Salt, P));
      pragma Assert (Valid_Frame (B, Pos, Salt, P));
   end Parse_Frame;

   procedure Put_Frame (Out_B : in out Bytes; Salt : U64; Payload : Bytes; N : out Offset) is
      L : constant Offset := Payload'Length;
      C : constant U32 := Frame_Crc (Salt, U32 (L), Payload);
   begin
      N := Frame_Len (L);
      Put32 (Out_B, 0, U32 (L));
      Put32 (Out_B, 4, C);
      Out_B (8 .. 7 + L) := Payload;
      Out_B (8 + L .. N - 1) := [others => 0];
   end Put_Frame;

   procedure Lemma_Valid_Parts (B : Bytes; Pos : Offset; Salt : U64; P : Params) is
      pragma Unreferenced (B, Pos, Salt, P);
   begin
      null;
   end Lemma_Valid_Parts;

   procedure Lemma_Len_Bound (B : Bytes; Pos : Offset; P : Params) is
      V : constant U32 := Get32 (B, Pos);
   begin
      Lemma_Len_At (B, Pos);
      pragma Assert (V >= Min_Body);
      pragma Assert (V <= P.Max_Body);
      pragma Assert (V <= Max_Body_Limit);
      pragma Assert (Offset (V) <= Max_Body_Limit);
   end Lemma_Len_Bound;

   procedure Lemma_Frame_Round_Trip (E : Bytes; Salt : U64; P : Params; Payload : Bytes; L : U32) is
      pragma Unreferenced (P);
   begin
      Lemma_Len_At (E, 0);
      Crc.Lemma_Model_Equal
        (Crc.Update (Crc.Update (0, Le64 (Salt)), Le32 (L)), Payload, E (8 .. 7 + Offset (L)));
   end Lemma_Frame_Round_Trip;

   procedure Lemma_Frame_Reencode (B : Bytes; Salt : U64; P : Params) is
      L : constant Offset := Len_At (B, 0);
      E : Bytes (0 .. Frame_Len (L) - 1) := [others => 0];
      N : Offset;
   begin
      Lemma_Len_At (B, 0);
      Lemma_Valid_Parts (B, 0, Salt, P);
      Lemma_Len_Bound (B, 0, P);
      Put_Frame (E, Salt, B (8 .. 7 + L), N);
      pragma Assert (Get32 (E, 0) = Get32 (B, 0));
      pragma Assert (Get32 (E, 4) = Get32 (B, 4));
      pragma Assert (for all K in 0 .. L - 1 => E (8 + K) = B (8 + K));
      Lemma_Same32 (E, 0, B, 0);
      Lemma_Same32 (E, 4, B, 4);
      pragma Assert (Fits (B, 0, Frame_Len (L)));
      pragma Assert (N = Frame_Len (L));
      pragma Assert (N - 1 <= B'Last);
      pragma Assert (for all J in Offset range 0 .. N - 1 => E (J) = B (J));
   end Lemma_Frame_Reencode;
end Core.Frames;
