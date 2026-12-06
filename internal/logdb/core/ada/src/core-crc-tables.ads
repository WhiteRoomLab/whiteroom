with Core.Crc.Bits;

private package Core.Crc.Tables with SPARK_Mode, Pure is
   subtype Slot is Natural range 0 .. 7;

   --  Table K is the register after the byte B and K zero bytes (Zn (K + 1)); proved against Table_Data's constant.
   function T (K : Slot; B : Byte) return U32
   with Global => null, Inline, Post => T'Result = Bits.Zn (K + 1, U32 (B));
end Core.Crc.Tables;
