package body Core.Headers with SPARK_Mode is
   function Words_Crc (W0, W1, W2, W3, W4, W5, W6 : U64; V7 : U32) return U32 is
      L : Bytes (0 .. 59) := [others => 0];
   begin
      Put64 (L, 0, W0);
      Put64 (L, 8, W1);
      Put64 (L, 16, W2);
      Put64 (L, 24, W3);
      Put64 (L, 32, W4);
      Put64 (L, 40, W5);
      Put64 (L, 48, W6);
      Put32 (L, 56, V7);
      return Crc.Checksum (L);
   end Words_Crc;

   ----------------------------------------------------------------------------------------------------------------
   --  Segment header

   procedure Parse_Seg_Header
     (B : Bytes; P : Params; Gen, Index : U64; H : out Seg_Header; F : out Failures.Failure)
   is
      V : U32;
      R : Seg_Header;
   begin
      H := Null_Seg;
      F := Failures.No_Failure;
      if Unreadable (B, 0, P, Magic_Seg) then
         F := Failures.Unread_Version (Get32 (B, 8));
         return;
      end if;
      if B'Length < Seg_Size then
         F := Failures.Corruption (Failures.Short_File);
         return;
      end if;
      if Get64 (B, 0) /= Magic_Seg then
         F := Failures.Corruption (Failures.Not_Segment);
         return;
      end if;
      V := Get32 (B, 8);
      if V < Oldest (P) or else V > P.Current then
         F := Failures.Corruption (Failures.Bad_Format_Version, U64 (V));
         return;
      end if;
      if Raw_Crc (B, 0) /= Get32 (B, 60) then
         F := Failures.Corruption (Failures.Bad_Header_CRC);
         return;
      end if;
      if Get32 (B, 12) /= Seg_Size then
         F := Failures.Corruption (Failures.Bad_Header_Size, U64 (Get32 (B, 12)));
         return;
      end if;
      if Get64 (B, 48) /= 0 or else Get32 (B, 56) /= 0 then
         F := Failures.Corruption (Failures.Nonzero_Reserved);
         return;
      end if;
      R := Seg_Of (B, 0);
      if R.Gen /= Gen or else R.Index /= Index then
         F := Failures.Corruption (Failures.Wrong_Names, R.Gen, R.Index);
         return;
      end if;
      H := R;
   end Parse_Seg_Header;

   procedure Put_Seg_Header (B : in out Bytes; O : Offset; H : Seg_Header) is
   begin
      Put64 (B, O, Magic_Seg);
      Put32 (B, O + 8, H.Version);
      Put32 (B, O + 12, Seg_Size);
      Put64 (B, O + 16, H.Gen);
      Put64 (B, O + 24, H.Index);
      Put64 (B, O + 32, H.First_Seq);
      Put64 (B, O + 40, H.Salt);
      Put64 (B, O + 48, 0);
      Put32 (B, O + 56, 0);
      Put32 (B, O + 60, Raw_Crc (B, O));
   end Put_Seg_Header;

   procedure Lemma_Seg_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; H : Seg_Header) is
      pragma Unreferenced (H);
   begin
      Lemma_Same64 (A, AO, B, BO);
      Lemma_Same32 (A, AO + 8, B, BO + 8);
      Lemma_Same32 (A, AO + 12, B, BO + 12);
      Lemma_Same64 (A, AO + 16, B, BO + 16);
      Lemma_Same64 (A, AO + 24, B, BO + 24);
      Lemma_Same64 (A, AO + 32, B, BO + 32);
      Lemma_Same64 (A, AO + 40, B, BO + 40);
      Lemma_Same64 (A, AO + 48, B, BO + 48);
      Lemma_Same32 (A, AO + 56, B, BO + 56);
      Lemma_Same32 (A, AO + 60, B, BO + 60);
   end Lemma_Seg_Unique;

   procedure Lemma_Seg_Round_Trip (P : Params; H : Seg_Header) is
      E : Bytes (0 .. Seg_Size - 1) := [others => 0];
      R : Seg_Header;
      F : Failures.Failure;
   begin
      Put_Seg_Header (E, 0, H);
      Parse_Seg_Header (E, P, H.Gen, H.Index, R, F);
      pragma Assert (F.Kind = Failures.Ok);
      pragma Assert (R = H);
   end Lemma_Seg_Round_Trip;

   procedure Lemma_Seg_Reencode (B : Bytes; P : Params; Gen, Index : U64) is
      E : Bytes (0 .. Seg_Size - 1) := [others => 0];
      H : Seg_Header;
      F : Failures.Failure;
   begin
      Parse_Seg_Header (B, P, Gen, Index, H, F);
      if F.Kind = Failures.Ok then
         Put_Seg_Header (E, 0, H);
         Lemma_Seg_Unique (E, 0, B, 0, H);
         pragma Assert (for all J in Offset range 0 .. Seg_Size - 1 => E (J) = B (J));
      end if;
   end Lemma_Seg_Reencode;

   ----------------------------------------------------------------------------------------------------------------
   --  Slot of the head

   --  The checks of a slot of 64 bytes at O that come after the size: those of the head, which has looked at the
   --  versions already, and of a slot alone, which does so too.
   procedure Check_Slot (B : Bytes; O : Offset; P : Params; I : U64; S : out Head_Slot; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then I <= 1 and then Fits (B, O, Slot_Size) and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then F.Kind /= Failures.Version
       and then (F.Kind = Failures.Ok) = Slot_Accepts (B, O, P, I)
       and then (if F.Kind = Failures.Ok then S = Slot_Of (B, O));

   procedure Check_Slot (B : Bytes; O : Offset; P : Params; I : U64; S : out Head_Slot; F : out Failures.Failure) is
      V : U32;
      R : Head_Slot;
   begin
      S := Null_Slot;
      F := Failures.No_Failure;
      if Get64 (B, O) /= Magic_Head then
         F := Failures.Corruption (Failures.Not_Head);
         return;
      end if;
      V := Get32 (B, O + 8);
      if V < Oldest (P) or else V > P.Current then
         F := Failures.Corruption (Failures.Bad_Format_Version, U64 (V));
         return;
      end if;
      if Raw_Crc (B, O) /= Get32 (B, O + 60) then
         F := Failures.Corruption (Failures.Bad_Slot_CRC);
         return;
      end if;
      if Get32 (B, O + 12) /= 0 then
         F := Failures.Corruption (Failures.Nonzero_Reserved);
         return;
      end if;
      R := Slot_Of (B, O);
      if not Slot_Fields_Ok (R, I) then
         F := Failures.Corruption (Failures.Bad_Slot_Fields);
         return;
      end if;
      S := R;
   end Check_Slot;

   procedure Parse_Head_Slot (B : Bytes; P : Params; I : U64; S : out Head_Slot; F : out Failures.Failure) is
   begin
      S := Null_Slot;
      if Unreadable (B, 0, P, Magic_Head) then
         F := Failures.Unread_Version (Get32 (B, 8));
         return;
      end if;
      if B'Length < Slot_Size then
         F := Failures.Corruption (Failures.Short_File);
         return;
      end if;
      Check_Slot (B, 0, P, I, S, F);
   end Parse_Head_Slot;

   procedure Parse_Head (B : Bytes; P : Params; S : out Head_Slot; Older : out Boolean; F : out Failures.Failure) is
      S0, S1 : Head_Slot;
      F0, F1 : Failures.Failure;
   begin
      S := Null_Slot;
      Older := False;
      F := Failures.No_Failure;
      if Unreadable (B, 0, P, Magic_Head) then
         F := Failures.Unread_Version (Get32 (B, 8));
         return;
      end if;
      if Unreadable (B, Slot_Size, P, Magic_Head) then
         F := Failures.Unread_Version (Get32 (B, Slot_Size + 8));
         return;
      end if;
      Older := Head_Older (B, P);
      if B'Length /= Head_Size then
         F := Failures.Corruption (Failures.Bad_File_Size, U64 (B'Length), Head_Size);
         return;
      end if;
      Check_Slot (B, 0, P, 0, S0, F0);
      Check_Slot (B, Slot_Size, P, 1, S1, F1);
      if F0.Kind = Failures.Ok then
         if F1.Kind = Failures.Ok and then S0.Counter < S1.Counter then
            S := S1;
         else
            S := S0;
         end if;
      elsif F1.Kind = Failures.Ok then
         S := S1;
      else
         F := Failures.Corruption (Failures.No_Valid_Slot);
      end if;
   end Parse_Head;

   procedure Put_Head_Slot (B : in out Bytes; O : Offset; S : Head_Slot) is
   begin
      Put64 (B, O, Magic_Head);
      Put32 (B, O + 8, S.Version);
      Put32 (B, O + 12, 0);
      Put64 (B, O + 16, S.Counter);
      Put64 (B, O + 24, S.Gen);
      Put64 (B, O + 32, S.Seg);
      Put64 (B, O + 40, S.End_Off);
      Put64 (B, O + 48, S.Seq);
      Put32 (B, O + 56, S.Rec_Crc);
      Put32 (B, O + 60, Raw_Crc (B, O));
   end Put_Head_Slot;

   procedure Lemma_Slot_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; S : Head_Slot) is
      pragma Unreferenced (S);
   begin
      Lemma_Same64 (A, AO, B, BO);
      Lemma_Same32 (A, AO + 8, B, BO + 8);
      Lemma_Same32 (A, AO + 12, B, BO + 12);
      Lemma_Same64 (A, AO + 16, B, BO + 16);
      Lemma_Same64 (A, AO + 24, B, BO + 24);
      Lemma_Same64 (A, AO + 32, B, BO + 32);
      Lemma_Same64 (A, AO + 40, B, BO + 40);
      Lemma_Same64 (A, AO + 48, B, BO + 48);
      Lemma_Same32 (A, AO + 56, B, BO + 56);
      Lemma_Same32 (A, AO + 60, B, BO + 60);
   end Lemma_Slot_Unique;

   procedure Lemma_Slot_Round_Trip (P : Params; S : Head_Slot) is
      E : Bytes (0 .. Slot_Size - 1) := [others => 0];
      R : Head_Slot;
      F : Failures.Failure;
   begin
      Put_Head_Slot (E, 0, S);
      Parse_Head_Slot (E, P, S.Counter mod 2, R, F);
      pragma Assert (F.Kind = Failures.Ok);
      pragma Assert (R = S);
   end Lemma_Slot_Round_Trip;

   procedure Lemma_Head_Round_Trip (P : Params; S : Head_Slot) is
      E     : Bytes (0 .. Head_Size - 1) := [others => 0];
      At_O  : constant Offset := Offset (S.Counter mod 2) * Slot_Size;
      R     : Head_Slot;
      Older : Boolean;
      F     : Failures.Failure;
   begin
      Put_Head_Slot (E, At_O, S);
      Parse_Head (E, P, R, Older, F);
      pragma Assert (F.Kind = Failures.Ok);
      pragma Assert (R = S);
      pragma Assert (Older = (S.Version /= P.Current));
   end Lemma_Head_Round_Trip;

   procedure Lemma_Head_Reencode (B : Bytes; P : Params) is
      E     : Bytes (0 .. Slot_Size - 1) := [others => 0];
      S     : Head_Slot;
      Older : Boolean;
      F     : Failures.Failure;
   begin
      Parse_Head (B, P, S, Older, F);
      if F.Kind = Failures.Ok then
         Put_Head_Slot (E, 0, S);
         if S.Counter mod 2 = 0 then
            Lemma_Slot_Unique (E, 0, B, 0, S);
            pragma Assert (for all J in Offset range 0 .. Slot_Size - 1 => E (J) = B (J));
         else
            Lemma_Slot_Unique (E, 0, B, Slot_Size, S);
            pragma Assert (for all J in Offset range 0 .. Slot_Size - 1 => E (J) = B (Slot_Size + J));
         end if;
      end if;
   end Lemma_Head_Reencode;

   ----------------------------------------------------------------------------------------------------------------
   --  Header of an object file

   procedure Parse_Obj_Header (B : Bytes; P : Params; V : out U32; F : out Failures.Failure) is
      W : U32;
   begin
      V := 0;
      F := Failures.No_Failure;
      if Unreadable (B, 0, P, Magic_Obj) then
         F := Failures.Unread_Version (Get32 (B, 8));
         return;
      end if;
      if B'Length < Obj_Size then
         F := Failures.Corruption (Failures.Short_File);
         return;
      end if;
      if Get64 (B, 0) /= Magic_Obj then
         F := Failures.Corruption (Failures.Not_Object);
         return;
      end if;
      W := Get32 (B, 8);
      if W < Oldest (P) or else W > P.Current then
         F := Failures.Corruption (Failures.Bad_Format_Version, U64 (W));
         return;
      end if;
      if B (12) = 1 then
         F := Failures.Corruption (Failures.Sealed_Envelope);
         return;
      end if;
      if B (12) /= 0 then
         F := Failures.Corruption (Failures.Unknown_Envelope, U64 (B (12)));
         return;
      end if;
      if B (13) /= 0 or else B (14) /= 0 or else B (15) /= 0 then
         F := Failures.Corruption (Failures.Nonzero_Reserved);
         return;
      end if;
      V := W;
   end Parse_Obj_Header;

   procedure Put_Obj_Header (B : in out Bytes; O : Offset; V : U32) is
   begin
      Put64 (B, O, Magic_Obj);
      Put32 (B, O + 8, V);
      Put32 (B, O + 12, 0);
   end Put_Obj_Header;

   procedure Lemma_Obj_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; V : U32) is
      pragma Unreferenced (V);
   begin
      Lemma_Same64 (A, AO, B, BO);
      Lemma_Same32 (A, AO + 8, B, BO + 8);
      Lemma_Same32 (A, AO + 12, B, BO + 12);
   end Lemma_Obj_Unique;

   procedure Lemma_Obj_Round_Trip (P : Params; V : U32) is
      E : Bytes (0 .. Obj_Size - 1) := [others => 0];
      R : U32;
      F : Failures.Failure;
   begin
      Put_Obj_Header (E, 0, V);
      Parse_Obj_Header (E, P, R, F);
      pragma Assert (F.Kind = Failures.Ok);
      pragma Assert (R = V);
   end Lemma_Obj_Round_Trip;

   procedure Lemma_Obj_Reencode (B : Bytes; P : Params) is
      E : Bytes (0 .. Obj_Size - 1) := [others => 0];
      V : U32;
      F : Failures.Failure;
   begin
      Parse_Obj_Header (B, P, V, F);
      if F.Kind = Failures.Ok then
         Put_Obj_Header (E, 0, V);
         Lemma_Obj_Unique (E, 0, B, 0, V);
         pragma Assert (for all J in Offset range 0 .. Obj_Size - 1 => E (J) = B (J));
      end if;
   end Lemma_Obj_Reencode;

   ----------------------------------------------------------------------------------------------------------------
   --  Header of a checkpoint

   procedure Parse_Ckp_Header (B : Bytes; P : Params; H : out Ckp_Header; F : out Failures.Failure) is
      V : U32;
      R : Ckp_Header;
   begin
      H := Null_Ckp;
      F := Failures.No_Failure;
      if Unreadable (B, 0, P, Magic_Ckp) then
         F := Failures.Unread_Version (Get32 (B, 8));
         return;
      end if;
      if B'Length < Ckp_Size then
         F := Failures.Corruption (Failures.Short_File);
         return;
      end if;
      if Get64 (B, 0) /= Magic_Ckp then
         F := Failures.Corruption (Failures.Not_Checkpoint);
         return;
      end if;
      V := Get32 (B, 8);
      if V < Oldest (P) or else V > P.Current then
         F := Failures.Corruption (Failures.Bad_Format_Version, U64 (V));
         return;
      end if;
      if Raw_Crc (B, 0) /= Get32 (B, 60) then
         F := Failures.Corruption (Failures.Bad_Header_CRC);
         return;
      end if;
      R := Ckp_Of (B, 0);
      if not Ckp_Fields_Ok (R) then
         F := Failures.Corruption (Failures.Bad_Header_Fields);
         return;
      end if;
      H := R;
   end Parse_Ckp_Header;

   procedure Check_Ckp_File (B : Bytes; P : Params; H : out Ckp_Header; F : out Failures.Failure) is
      R    : Ckp_Header;
      Want : U64;
   begin
      H := Null_Ckp;
      Parse_Ckp_Header (B, P, R, F);
      if F.Kind /= Failures.Ok then
         return;
      end if;
      Want := Ckp_Size + R.Body_Len;
      if U64 (B'Length) /= Want then
         F := Failures.Corruption (Failures.Bad_File_Size, U64 (B'Length), Want);
         return;
      end if;
      if Crc.Checksum (B (Ckp_Size .. B'Last)) /= R.Body_Crc then
         F := Failures.Corruption (Failures.Bad_Body_CRC);
         return;
      end if;
      H := R;
   end Check_Ckp_File;

   procedure Put_Ckp_Header (B : in out Bytes; O : Offset; H : Ckp_Header) is
   begin
      Put64 (B, O, Magic_Ckp);
      Put32 (B, O + 8, H.Version);
      Put32 (B, O + 12, H.Rec_Crc);
      Put64 (B, O + 16, H.Gen);
      Put64 (B, O + 24, H.Seq);
      Put64 (B, O + 32, H.Seg);
      Put64 (B, O + 40, H.Off);
      Put64 (B, O + 48, H.Body_Len);
      Put32 (B, O + 56, H.Body_Crc);
      Put32 (B, O + 60, Raw_Crc (B, O));
   end Put_Ckp_Header;

   procedure Lemma_Ckp_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; H : Ckp_Header) is
      pragma Unreferenced (H);
   begin
      Lemma_Same64 (A, AO, B, BO);
      Lemma_Same32 (A, AO + 8, B, BO + 8);
      Lemma_Same32 (A, AO + 12, B, BO + 12);
      Lemma_Same64 (A, AO + 16, B, BO + 16);
      Lemma_Same64 (A, AO + 24, B, BO + 24);
      Lemma_Same64 (A, AO + 32, B, BO + 32);
      Lemma_Same64 (A, AO + 40, B, BO + 40);
      Lemma_Same64 (A, AO + 48, B, BO + 48);
      Lemma_Same32 (A, AO + 56, B, BO + 56);
      Lemma_Same32 (A, AO + 60, B, BO + 60);
   end Lemma_Ckp_Unique;

   procedure Lemma_Ckp_Round_Trip (P : Params; H : Ckp_Header) is
      E : Bytes (0 .. Ckp_Size - 1) := [others => 0];
      R : Ckp_Header;
      F : Failures.Failure;
   begin
      Put_Ckp_Header (E, 0, H);
      Parse_Ckp_Header (E, P, R, F);
      pragma Assert (F.Kind = Failures.Ok);
      pragma Assert (R = H);
   end Lemma_Ckp_Round_Trip;

   procedure Lemma_Ckp_Reencode (B : Bytes; P : Params) is
      E : Bytes (0 .. Ckp_Size - 1) := [others => 0];
      H : Ckp_Header;
      F : Failures.Failure;
   begin
      Parse_Ckp_Header (B, P, H, F);
      if F.Kind = Failures.Ok then
         Put_Ckp_Header (E, 0, H);
         Lemma_Ckp_Unique (E, 0, B, 0, H);
         pragma Assert (for all J in Offset range 0 .. Ckp_Size - 1 => E (J) = B (J));
      end if;
   end Lemma_Ckp_Reencode;
end Core.Headers;
