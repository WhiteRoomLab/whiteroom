with Core.Crc.Bits; use Core.Crc.Bits;
with Core.Crc.Zero; use Core.Crc.Zero;
with Core.Crc.Hw;
with Core.Crc.Tables; use Core.Crc.Tables;

package body Core.Crc with SPARK_Mode is
   --  The C side asks CPUID on each call (30 ns here, microseconds in a VM); software takes 8 us for 16 KiB: it pays.
   Hw_Min : constant := 16384;

   function Model (C : U32; B : Bytes) return U32
   is (not Fold (not C, B, B'Length));

   procedure Lemma_Model_Equal (C : U32; A, B : Bytes) is
   begin
      Lemma_Fold_Equal (not C, A, B, A'Length);
   end Lemma_Model_Equal;

   function Update (C : U32; B : Bytes) return U32 is
      Done : Boolean;
      R    : U32;
   begin
      if B'Length >= Hw_Min then
         Hw.Try (C, B, Done, R);
         if Done then
            return R;
         end if;
      end if;
      return Update_Soft (C, B);
   end Update;

   function Update_Soft (C : U32; B : Bytes) return U32 is
      R      : U32 := not C;
      Chunks : constant Offset := B'Length / 8;
   begin
      for K in 0 .. Chunks - 1 loop
         declare
            I  : constant Offset := B'First + K * 8;
            Lo : constant U32 :=
              R xor (U32 (B (I)) or U32 (B (I + 1)) * 2**8 or U32 (B (I + 2)) * 2**16 or U32 (B (I + 3)) * 2**24);
            Old : constant U32 := R with Ghost;
         begin
            Lemma_Fold_Eight (not C, B, K * 8);
            pragma Assert (Old = Fold (not C, B, K * 8));
            pragma Assert
              (Fold (not C, B, (K + 1) * 8)
               = Step
                   (Step
                      (Step
                         (Step (Step (Step (Step (Step (Old, B (I)), B (I + 1)), B (I + 2)), B (I + 3)), B (I + 4)),
                          B (I + 5)),
                       B (I + 6)),
                    B (I + 7)));
            Lemma_Eight (Old, B (I), B (I + 1), B (I + 2), B (I + 3), B (I + 4), B (I + 5), B (I + 6), B (I + 7));
            pragma Assert (Lo = Word (Old, B (I), B (I + 1), B (I + 2), B (I + 3)));
            pragma Assert (T (7, Byte (Lo and 16#FF#)) = Zn (8, Lo and 16#FF#));
            pragma Assert (T (6, Byte ((Lo / 2**8) and 16#FF#)) = Zn (7, (Lo / 2**8) and 16#FF#));
            pragma Assert (T (5, Byte ((Lo / 2**16) and 16#FF#)) = Zn (6, (Lo / 2**16) and 16#FF#));
            pragma Assert (T (4, Byte (Lo / 2**24)) = Zn (5, Lo / 2**24));
            R :=
              T (7, Byte (Lo and 16#FF#)) xor T (6, Byte ((Lo / 2**8) and 16#FF#))
              xor T (5, Byte ((Lo / 2**16) and 16#FF#)) xor T (4, Byte (Lo / 2**24))
              xor T (3, B (I + 4)) xor T (2, B (I + 5)) xor T (1, B (I + 6)) xor T (0, B (I + 7));
            pragma Assert
              (R = Eight (Old, B (I), B (I + 1), B (I + 2), B (I + 3), B (I + 4), B (I + 5), B (I + 6), B (I + 7)));
         end;
         pragma Loop_Invariant (R = Fold (not C, B, (K + 1) * 8));
      end loop;
      for I in B'First + Chunks * 8 .. B'Last loop
         Lemma_Z_Split (R xor U32 (B (I)));
         R := T (0, Byte (R and 16#FF#) xor B (I)) xor (R / 2**8);
         pragma Loop_Invariant (R = Fold (not C, B, I - B'First + 1));
      end loop;
      return not R;
   end Update_Soft;
end Core.Crc;
