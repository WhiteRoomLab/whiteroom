package body Core.Le with SPARK_Mode is
   procedure Put32 (B : in out Bytes; I : Offset; V : U32) is
   begin
      B (I) := Byte (V and 16#FF#);
      B (I + 1) := Byte ((V / 2**8) and 16#FF#);
      B (I + 2) := Byte ((V / 2**16) and 16#FF#);
      B (I + 3) := Byte (V / 2**24);
   end Put32;

   procedure Put64 (B : in out Bytes; I : Offset; V : U64) is
   begin
      Put32 (B, I, U32 (V and 16#FFFF_FFFF#));
      Put32 (B, I + 4, U32 (V / 2**32));
   end Put64;

   procedure Lemma_Same32 (A : Bytes; AI : Offset; B : Bytes; BI : Offset) is
   begin
      null;
   end Lemma_Same32;

   procedure Lemma_Same64 (A : Bytes; AI : Offset; B : Bytes; BI : Offset) is
   begin
      Lemma_Same32 (A, AI, B, BI);
      Lemma_Same32 (A, AI + 4, B, BI + 4);
   end Lemma_Same64;
end Core.Le;
