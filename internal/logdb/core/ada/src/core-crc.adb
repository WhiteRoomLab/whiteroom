with Core.Crc.Hw;
with Core.Crc.Tables; use Core.Crc.Tables;

package body Core.Crc with SPARK_Mode is
   --  The C side asks CPUID on each call (30 ns here, microseconds in a VM); software takes 8 us for 16 KiB: it pays.
   Hw_Min : constant := 16384;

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
         begin
            R :=
              T (7, Byte (Lo and 16#FF#)) xor T (6, Byte ((Lo / 2**8) and 16#FF#))
              xor T (5, Byte ((Lo / 2**16) and 16#FF#)) xor T (4, Byte (Lo / 2**24))
              xor T (3, B (I + 4)) xor T (2, B (I + 5)) xor T (1, B (I + 6)) xor T (0, B (I + 7));
         end;
      end loop;
      for I in B'First + Chunks * 8 .. B'Last loop
         R := T (0, Byte (R and 16#FF#) xor B (I)) xor (R / 2**8);
      end loop;
      return not R;
   end Update_Soft;
end Core.Crc;
