package Core.Crc.Hw with SPARK_Mode, Pure is
   --  Done is False if there is no hardware CRC on this CPU; then R is not the result.
   procedure Try (C : U32; B : Bytes; Done : out Boolean; R : out U32)
   with Global => null, Always_Terminates, Pre => B'Last < Offset'Last;
end Core.Crc.Hw;
