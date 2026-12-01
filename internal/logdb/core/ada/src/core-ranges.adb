package body Core.Ranges with SPARK_Mode is
   procedure Lemma_Join (A : Bytes; AP : Offset; B : Bytes; BP : Offset; L1, L2 : Offset) is
   begin
      null;
   end Lemma_Join;

   procedure Lemma_Same_Rel (A : Bytes; AP : Offset; B : Bytes; BP : Offset; L : Offset) is
   begin
      for J in AP .. AP + L - 1 loop
         pragma Loop_Invariant (for all I in Offset range AP .. J - 1 => A (I) = B (I - AP + BP));
         pragma Assert (A (AP + (J - AP)) = B (BP + (J - AP)));
      end loop;
   end Lemma_Same_Rel;

   procedure Lemma_Same_Via (A : Bytes; AP : Offset; M : Bytes; B : Bytes; BP : Offset; L : Offset) is
   begin
      for J in AP .. AP + L - 1 loop
         pragma Loop_Invariant (for all I in Offset range AP .. J - 1 => A (I) = B (I - AP + BP));
         pragma Assert (A (AP + (J - AP)) = M (M'First + (J - AP)));
         pragma Assert (M (M'First + (J - AP)) = B (BP + (J - AP)));
      end loop;
   end Lemma_Same_Via;

   procedure Lemma_One (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
   begin
      null;
   end Lemma_One;
end Core.Ranges;
