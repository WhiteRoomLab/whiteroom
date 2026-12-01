package Core.Le with SPARK_Mode, Pure is
   --  Little-endian integers in a buffer, as the formats of the engine lay them out.

   --  N bytes (N >= 1) of B start at O.
   function Fits (B : Bytes; O : Offset; N : Offset) return Boolean
   is (O >= B'First and then O <= B'Last and then B'Last - O >= N - 1)
   with Pre => N >= 1;

   function Get32 (B : Bytes; I : Offset) return U32
   is (U32 (B (I)) or U32 (B (I + 1)) * 2**8 or U32 (B (I + 2)) * 2**16 or U32 (B (I + 3)) * 2**24)
   with Pre => Fits (B, I, 4);

   function Get64 (B : Bytes; I : Offset) return U64
   is (U64 (Get32 (B, I)) or U64 (Get32 (B, I + 4)) * 2**32)
   with Pre => Fits (B, I, 8);

   procedure Put32 (B : in out Bytes; I : Offset; V : U32)
   with
     Pre  => Fits (B, I, 4),
     Post =>
       Get32 (B, I) = V and then (for all J in B'Range => (if J < I or else J > I + 3 then B (J) = B'Old (J)));

   procedure Put64 (B : in out Bytes; I : Offset; V : U64)
   with
     Pre  => Fits (B, I, 8),
     Post =>
       Get64 (B, I) = V and then (for all J in B'Range => (if J < I or else J > I + 7 then B (J) = B'Old (J)));

   --  Equal integers are equal bytes.
   procedure Lemma_Same32 (A : Bytes; AI : Offset; B : Bytes; BI : Offset)
   with
     Ghost,
     Pre  => Fits (A, AI, 4) and then Fits (B, BI, 4) and then Get32 (A, AI) = Get32 (B, BI),
     Post => (for all K in Offset range 0 .. 3 => A (AI + K) = B (BI + K));

   procedure Lemma_Same64 (A : Bytes; AI : Offset; B : Bytes; BI : Offset)
   with
     Ghost,
     Pre  => Fits (A, AI, 8) and then Fits (B, BI, 8) and then Get64 (A, AI) = Get64 (B, BI),
     Post => (for all K in Offset range 0 .. 7 => A (AI + K) = B (BI + K));
end Core.Le;
