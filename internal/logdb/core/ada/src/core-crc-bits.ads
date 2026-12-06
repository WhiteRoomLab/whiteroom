with Core.Crc.Zero; use Core.Crc.Zero;

--  The reference model of CRC-32C, byte by byte on Z, for the proof of Core.Crc; out of sight of the units that use
--  the CRC.
private package Core.Crc.Bits with SPARK_Mode, Pure is
   --  Z, N times.
   function Zn (N : Natural; R : U32) return U32
   is (if N = 0 then R else Z (Zn (N - 1, R)))
   with Ghost, Subprogram_Variant => (Decreases => N);

   --  One byte into the register.
   function Step (R : U32; B : Byte) return U32
   is (Z (R xor U32 (B)))
   with Ghost;

   --  The register after the first N bytes of B, from R.
   function Fold (R : U32; B : Bytes; N : Offset) return U32
   is (if N = 0 then R else Step (Fold (R, B, N - 1), B (B'First + (N - 1))))
   with Ghost, Pre => N <= B'Length, Subprogram_Variant => (Decreases => N);

   procedure Lemma_Fold_Equal (R : U32; A, B : Bytes; N : Offset)
   with
     Ghost,
     Always_Terminates,
     Subprogram_Variant => (Decreases => N),
     Pre                =>
       N <= A'Length
       and then N <= B'Length
       and then (for all K in Offset range 0 .. N - 1 => A (A'First + K) = B (B'First + K)),
     Post               => Fold (R, A, N) = Fold (R, B, N);

   procedure Lemma_Zn_Lin (N : Natural; A, B : U32)
   with
     Ghost,
     Always_Terminates,
     Subprogram_Variant => (Decreases => N),
     Post               => Zn (N, A xor B) = (Zn (N, A) xor Zn (N, B));

   --  The word of four bytes, as the slicing reads it, on the register R.
   function Word (R : U32; B0, B1, B2, B3 : Byte) return U32
   is (R xor U32 (B0) xor U32 (B1) * 2**8 xor U32 (B2) * 2**16 xor U32 (B3) * 2**24)
   with Ghost;

   --  Eight bytes at once, as the slicing-by-8 tables (Zn (K + 1, B) is table K) compute them.
   function Eight (R : U32; B0, B1, B2, B3, B4, B5, B6, B7 : Byte) return U32
   is (Zn (8, Word (R, B0, B1, B2, B3) and 16#FF#)
       xor Zn (7, (Word (R, B0, B1, B2, B3) / 2**8) and 16#FF#)
       xor Zn (6, (Word (R, B0, B1, B2, B3) / 2**16) and 16#FF#)
       xor Zn (5, Word (R, B0, B1, B2, B3) / 2**24)
       xor Zn (4, U32 (B4)) xor Zn (3, U32 (B5)) xor Zn (2, U32 (B6)) xor Zn (1, U32 (B7)))
   with Ghost;

   procedure Lemma_Eight (R : U32; B0, B1, B2, B3, B4, B5, B6, B7 : Byte)
   with
     Ghost,
     Always_Terminates,
     Post =>
       Step (Step (Step (Step (Step (Step (Step (Step (R, B0), B1), B2), B3), B4), B5), B6), B7)
       = Eight (R, B0, B1, B2, B3, B4, B5, B6, B7);

   --  Fold, eight bytes on.
   procedure Lemma_Fold_Eight (R : U32; B : Bytes; N : Offset)
   with
     Ghost,
     Always_Terminates,
     Pre  => B'Last < Offset'Last and then B'Length >= 8 and then N <= B'Length - 8,
     Post =>
       Fold (R, B, N + 8)
       = Step
           (Step
              (Step
                 (Step
                    (Step
                       (Step
                          (Step (Step (Fold (R, B, N), B (B'First + N)), B (B'First + N + 1)), B (B'First + N + 2)),
                        B (B'First + N + 3)),
                     B (B'First + N + 4)),
                  B (B'First + N + 5)),
               B (B'First + N + 6)),
            B (B'First + N + 7));

   procedure Lemma_Zn_Next (N : Natural; X : U32)
   with
     Ghost,
     Always_Terminates,
     Pre  => N < 8,
     Post => Zn (N + 1, X) = Z (Zn (N, X)) and then Zn (0, X) = X;
end Core.Crc.Bits;
