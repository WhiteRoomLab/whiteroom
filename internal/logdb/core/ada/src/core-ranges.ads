--  Ghost aids for the proofs that two buffers hold the same bytes.
package Core.Ranges with SPARK_Mode, Pure is
   --  L bytes at P lie in B (P may be just past its end if L is 0).
   function Within (B : Bytes; P : Offset; L : Offset) return Boolean
   is (B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1 and then L <= B'Last + 1 - P);

   --  A and B have the same L bytes, at AP and at BP.
   function Same (A : Bytes; AP : Offset; B : Bytes; BP : Offset; L : Offset) return Boolean
   is (for all J in Offset range AP .. AP + L - 1 => A (J) = B (J - AP + BP))
   with Ghost, Pre => Within (A, AP, L) and then Within (B, BP, L);

   --  Equal stretches that follow one another are one equal stretch.
   procedure Lemma_Join (A : Bytes; AP : Offset; B : Bytes; BP : Offset; L1, L2 : Offset)
   with
     Ghost,
     Pre  =>
       L1 <= Max_Len
       and then L2 <= Max_Len
       and then Within (A, AP, L1 + L2)
       and then Within (B, BP, L1 + L2)
       and then Same (A, AP, B, BP, L1)
       and then Same (A, AP + L1, B, BP + L1, L2),
     Post => Same (A, AP, B, BP, L1 + L2);

   --  The same stretch, said by the offset from its start.
   procedure Lemma_Same_Rel (A : Bytes; AP : Offset; B : Bytes; BP : Offset; L : Offset)
   with
     Ghost,
     Pre  =>
       Within (A, AP, L)
       and then Within (B, BP, L)
       and then (for all K in Offset range 0 .. L - 1 => A (AP + K) = B (BP + K)),
     Post => Same (A, AP, B, BP, L);

   --  A stretch of A is that of M, which is that of B.
   procedure Lemma_Same_Via (A : Bytes; AP : Offset; M : Bytes; B : Bytes; BP : Offset; L : Offset)
   with
     Ghost,
     Pre  =>
       Within (A, AP, L)
       and then Within (B, BP, L)
       and then M'Last < Max_Len
       and then M'Length = L
       and then (for all K in Offset range 0 .. L - 1 => A (AP + K) = M (M'First + K))
       and then (for all K in Offset range 0 .. L - 1 => M (M'First + K) = B (BP + K)),
     Post => Same (A, AP, B, BP, L);

   --  A byte that is the same is a stretch of 1.
   procedure Lemma_One (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  => Within (A, AP, 1) and then Within (B, BP, 1) and then A (AP) = B (BP),
     Post => Same (A, AP, B, BP, 1);
end Core.Ranges;
