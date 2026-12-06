package body Core.Crc.Zero with SPARK_Mode is
   Poly : constant := 16#82F63B78#;

   --  One bit of the register. Not an expression function: the lemmas below see it through its contract only.
   function Round (X : U32) return U32
   with Ghost, Post => Round'Result = (if (X and 1) = 1 then (X / 2) xor Poly else X / 2);

   function Round (X : U32) return U32 is
   begin
      return (if (X and 1) = 1 then (X / 2) xor Poly else X / 2);
   end Round;

   function Z (R : U32) return U32
   is (Round (Round (Round (Round (Round (Round (Round (Round (R)))))))));

   procedure Lemma_Round_Lin (A, B : U32)
   with Ghost, Always_Terminates, Post => Round (A xor B) = (Round (A) xor Round (B));

   procedure Lemma_Round_Lin (A, B : U32) is
   begin
      null;
   end Lemma_Round_Lin;

   procedure Lemma_Z_Lin (A, B : U32) is
      A1 : constant U32 := Round (A);
      B1 : constant U32 := Round (B);
      A2 : constant U32 := Round (A1);
      B2 : constant U32 := Round (B1);
      A3 : constant U32 := Round (A2);
      B3 : constant U32 := Round (B2);
      A4 : constant U32 := Round (A3);
      B4 : constant U32 := Round (B3);
      A5 : constant U32 := Round (A4);
      B5 : constant U32 := Round (B4);
      A6 : constant U32 := Round (A5);
      B6 : constant U32 := Round (B5);
      A7 : constant U32 := Round (A6);
      B7 : constant U32 := Round (B6);
      A8 : constant U32 := Round (A7);
      B8 : constant U32 := Round (B7);
      X1 : constant U32 := Round (A xor B);
      X2 : constant U32 := Round (X1);
      X3 : constant U32 := Round (X2);
      X4 : constant U32 := Round (X3);
      X5 : constant U32 := Round (X4);
      X6 : constant U32 := Round (X5);
      X7 : constant U32 := Round (X6);
      X8 : constant U32 := Round (X7);
   begin
      Lemma_Round_Lin (A, B);
      pragma Assert (X1 = (A1 xor B1));
      Lemma_Round_Lin (A1, B1);
      pragma Assert (X2 = (A2 xor B2));
      Lemma_Round_Lin (A2, B2);
      pragma Assert (X3 = (A3 xor B3));
      Lemma_Round_Lin (A3, B3);
      pragma Assert (X4 = (A4 xor B4));
      Lemma_Round_Lin (A4, B4);
      pragma Assert (X5 = (A5 xor B5));
      Lemma_Round_Lin (A5, B5);
      pragma Assert (X6 = (A6 xor B6));
      Lemma_Round_Lin (A6, B6);
      pragma Assert (X7 = (A7 xor B7));
      Lemma_Round_Lin (A7, B7);
      pragma Assert (X8 = (A8 xor B8));
      pragma Assert (Z (A xor B) = X8);
      pragma Assert (Z (A) = A8);
      pragma Assert (Z (B) = B8);
   end Lemma_Z_Lin;

   procedure Lemma_Z_Split (R : U32) is
      H  : constant U32 := R and not 16#FF#;
      H1 : constant U32 := Round (H);
      H2 : constant U32 := Round (H1);
      H3 : constant U32 := Round (H2);
      H4 : constant U32 := Round (H3);
      H5 : constant U32 := Round (H4);
      H6 : constant U32 := Round (H5);
      H7 : constant U32 := Round (H6);
      H8 : constant U32 := Round (H7);
   begin
      pragma Assert (R = ((R and 16#FF#) xor H));
      Lemma_Z_Lin (R and 16#FF#, H);
      pragma Assert (H1 = H / 2);
      pragma Assert (H2 = H / 2**2);
      pragma Assert (H3 = H / 2**3);
      pragma Assert (H4 = H / 2**4);
      pragma Assert (H5 = H / 2**5);
      pragma Assert (H6 = H / 2**6);
      pragma Assert (H7 = H / 2**7);
      pragma Assert (H8 = H / 2**8);
      pragma Assert (Z (H) = H8);
      pragma Assert (H / 2**8 = R / 2**8);
   end Lemma_Z_Split;

   procedure Lemma_Table0 is
   begin
      null;
   end Lemma_Table0;
end Core.Crc.Zero;
