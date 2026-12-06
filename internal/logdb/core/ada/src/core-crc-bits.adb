package body Core.Crc.Bits with SPARK_Mode is
   procedure Lemma_Fold_Equal (R : U32; A, B : Bytes; N : Offset) is
   begin
      if N > 0 then
         Lemma_Fold_Equal (R, A, B, N - 1);
      end if;
   end Lemma_Fold_Equal;

   procedure Lemma_Zn_Lin (N : Natural; A, B : U32) is
   begin
      if N > 0 then
         Lemma_Zn_Lin (N - 1, A, B);
         Lemma_Z_Lin (Zn (N - 1, A), Zn (N - 1, B));
      end if;
   end Lemma_Zn_Lin;

   procedure Lemma_Shift (X : U32)
   with Ghost, Always_Terminates, Pre => X < 2**24, Post => Z (X * 2**8) = X;

   procedure Lemma_Shift (X : U32) is
   begin
      Lemma_Z_Split (X * 2**8);
      Lemma_Z_Lin (0, 0);
      pragma Assert (Z (0) = 0);
   end Lemma_Shift;

   procedure Lemma_Zn_Shift (N : Natural; X : U32)
   with
     Ghost,
     Always_Terminates,
     Subprogram_Variant => (Decreases => N),
     Pre                => N >= 1 and then X < 2**24,
     Post               => Zn (N, X * 2**8) = Zn (N - 1, X);

   procedure Lemma_Zn_Shift (N : Natural; X : U32) is
   begin
      if N = 1 then
         Lemma_Shift (X);
      else
         Lemma_Zn_Shift (N - 1, X);
      end if;
   end Lemma_Zn_Shift;

   procedure Lemma_Zn_Add (M, N : Natural; X : U32)
   with
     Ghost,
     Always_Terminates,
     Subprogram_Variant => (Decreases => M),
     Pre                => M <= 8 and then N <= 8,
     Post               => Zn (M, Zn (N, X)) = Zn (M + N, X);

   procedure Lemma_Zn_Add (M, N : Natural; X : U32) is
   begin
      if M > 0 then
         Lemma_Zn_Add (M - 1, N, X);
      end if;
   end Lemma_Zn_Add;

   procedure Lemma_First4 (R : U32; B0, B1, B2, B3 : Byte)
   with
     Ghost,
     Always_Terminates,
     Post => Step (Step (Step (Step (R, B0), B1), B2), B3) = Zn (4, Word (R, B0, B1, B2, B3));

   procedure Lemma_First4 (R : U32; B0, B1, B2, B3 : Byte) is
      P1 : constant U32 := R xor U32 (B0);
      P2 : constant U32 := P1 xor U32 (B1) * 2**8;
      P3 : constant U32 := P2 xor U32 (B2) * 2**16;
      W  : constant U32 := P3 xor U32 (B3) * 2**24;
      S1 : constant U32 := Step (R, B0);
      S2 : constant U32 := Step (S1, B1);
      S3 : constant U32 := Step (S2, B2);
      S4 : constant U32 := Step (S3, B3);
   begin
      pragma Assert (S1 = Zn (1, P1));
      Lemma_Zn_Lin (2, P1, U32 (B1) * 2**8);
      Lemma_Zn_Shift (2, U32 (B1));
      Lemma_Z_Lin (S1, U32 (B1));
      pragma Assert (S2 = Zn (2, P2));
      Lemma_Zn_Lin (3, P2, U32 (B2) * 2**16);
      Lemma_Zn_Shift (3, U32 (B2) * 2**8);
      Lemma_Zn_Shift (2, U32 (B2));
      Lemma_Z_Lin (S2, U32 (B2));
      pragma Assert (S3 = Zn (3, P3));
      Lemma_Zn_Lin (4, P3, U32 (B3) * 2**24);
      Lemma_Zn_Shift (4, U32 (B3) * 2**16);
      Lemma_Zn_Shift (3, U32 (B3) * 2**8);
      Lemma_Zn_Shift (2, U32 (B3));
      Lemma_Z_Lin (S3, U32 (B3));
      pragma Assert (S4 = Zn (4, W));
      pragma Assert (W = Word (R, B0, B1, B2, B3));
   end Lemma_First4;

   procedure Lemma_Last4 (S : U32; B4, B5, B6, B7 : Byte)
   with
     Ghost,
     Always_Terminates,
     Post =>
       Step (Step (Step (Step (S, B4), B5), B6), B7)
       = (Zn (4, S) xor Zn (4, U32 (B4)) xor Zn (3, U32 (B5)) xor Zn (2, U32 (B6)) xor Zn (1, U32 (B7)));

   procedure Lemma_Last4 (S : U32; B4, B5, B6, B7 : Byte) is
      S5 : constant U32 := Step (S, B4);
      S6 : constant U32 := Step (S5, B5);
      S7 : constant U32 := Step (S6, B6);
      S8 : constant U32 := Step (S7, B7);
      Q1 : constant U32 := Zn (1, S);
      Q2 : constant U32 := Zn (2, S);
      Q3 : constant U32 := Zn (3, S);
      Q4 : constant U32 := Zn (4, S);
   begin
      Lemma_Z_Lin (S, U32 (B4));
      pragma Assert (S5 = (Q1 xor Zn (1, U32 (B4))));
      Lemma_Z_Lin (S5, U32 (B5));
      Lemma_Z_Lin (Q1, Zn (1, U32 (B4)));
      pragma Assert (S6 = (Q2 xor Zn (2, U32 (B4)) xor Zn (1, U32 (B5))));
      Lemma_Z_Lin (S6, U32 (B6));
      Lemma_Z_Lin (Q2 xor Zn (2, U32 (B4)), Zn (1, U32 (B5)));
      Lemma_Z_Lin (Q2, Zn (2, U32 (B4)));
      pragma Assert (S7 = (Q3 xor Zn (3, U32 (B4)) xor Zn (2, U32 (B5)) xor Zn (1, U32 (B6))));
      Lemma_Z_Lin (S7, U32 (B7));
      Lemma_Z_Lin (Q3 xor Zn (3, U32 (B4)) xor Zn (2, U32 (B5)), Zn (1, U32 (B6)));
      Lemma_Z_Lin (Q3 xor Zn (3, U32 (B4)), Zn (2, U32 (B5)));
      Lemma_Z_Lin (Q3, Zn (3, U32 (B4)));
      pragma Assert (Z (S7) = (Q4 xor Zn (4, U32 (B4)) xor Zn (3, U32 (B5)) xor Zn (2, U32 (B6))));
      pragma Assert (Zn (1, U32 (B7)) = Z (U32 (B7)));
      pragma Assert (S8 = (Z (S7) xor Z (U32 (B7))));
      pragma Assert (S8 = (Q4 xor Zn (4, U32 (B4)) xor Zn (3, U32 (B5)) xor Zn (2, U32 (B6)) xor Zn (1, U32 (B7))));
   end Lemma_Last4;

   procedure Lemma_Word8 (W : U32)
   with
     Ghost,
     Always_Terminates,
     Post =>
       Zn (8, W)
       = (Zn (8, W and 16#FF#) xor Zn (7, (W / 2**8) and 16#FF#) xor Zn (6, (W / 2**16) and 16#FF#)
          xor Zn (5, W / 2**24));

   procedure Lemma_Word8 (W : U32) is
      W0 : constant U32 := W and 16#FF#;
      W1 : constant U32 := (W / 2**8) and 16#FF#;
      W2 : constant U32 := (W / 2**16) and 16#FF#;
      W3 : constant U32 := W / 2**24;
   begin
      pragma Assert (W = (W0 xor W1 * 2**8 xor W2 * 2**16 xor W3 * 2**24));
      Lemma_Zn_Lin (8, W0 xor W1 * 2**8 xor W2 * 2**16, W3 * 2**24);
      Lemma_Zn_Lin (8, W0 xor W1 * 2**8, W2 * 2**16);
      Lemma_Zn_Lin (8, W0, W1 * 2**8);
      Lemma_Zn_Shift (8, W1);
      Lemma_Zn_Shift (8, W2 * 2**8);
      Lemma_Zn_Shift (7, W2);
      Lemma_Zn_Shift (8, W3 * 2**16);
      Lemma_Zn_Shift (7, W3 * 2**8);
      Lemma_Zn_Shift (6, W3);
   end Lemma_Word8;

   procedure Lemma_Eight (R : U32; B0, B1, B2, B3, B4, B5, B6, B7 : Byte) is
      W : constant U32 := Word (R, B0, B1, B2, B3);
   begin
      Lemma_First4 (R, B0, B1, B2, B3);
      Lemma_Last4 (Step (Step (Step (Step (R, B0), B1), B2), B3), B4, B5, B6, B7);
      Lemma_Zn_Add (4, 4, W);
      Lemma_Word8 (W);
   end Lemma_Eight;

   procedure Lemma_Fold_Eight (R : U32; B : Bytes; N : Offset) is
   begin
      pragma Assert (Fold (R, B, N + 1) = Step (Fold (R, B, N), B (B'First + N)));
      pragma Assert (Fold (R, B, N + 2) = Step (Fold (R, B, N + 1), B (B'First + N + 1)));
      pragma Assert (Fold (R, B, N + 3) = Step (Fold (R, B, N + 2), B (B'First + N + 2)));
      pragma Assert (Fold (R, B, N + 4) = Step (Fold (R, B, N + 3), B (B'First + N + 3)));
      pragma Assert (Fold (R, B, N + 5) = Step (Fold (R, B, N + 4), B (B'First + N + 4)));
      pragma Assert (Fold (R, B, N + 6) = Step (Fold (R, B, N + 5), B (B'First + N + 5)));
      pragma Assert (Fold (R, B, N + 7) = Step (Fold (R, B, N + 6), B (B'First + N + 6)));
      pragma Assert (Fold (R, B, N + 8) = Step (Fold (R, B, N + 7), B (B'First + N + 7)));
   end Lemma_Fold_Eight;

   procedure Lemma_Zn_Next (N : Natural; X : U32) is
   begin
      null;
   end Lemma_Zn_Next;
end Core.Crc.Bits;
