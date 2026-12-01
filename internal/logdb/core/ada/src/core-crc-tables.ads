package Core.Crc.Tables with SPARK_Mode, Pure is
   subtype Slot is Natural range 0 .. 7;

   --  The values are hidden from the provers: with the 2048 constants visible, proving the CRC took 107-234 s and was
   --  nondeterministic; hidden, 9 s.
   function T (K : Slot; B : Byte) return U32
   with Global => null, Inline;
end Core.Crc.Tables;
