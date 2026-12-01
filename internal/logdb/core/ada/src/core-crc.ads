package Core.Crc with SPARK_Mode, Pure is
   --  CRC-32C (Castagnoli) as hash/crc32.Update computes it: the initial value C is the result of an earlier call.
   function Update (C : U32; B : Bytes) return U32
   with Pre => B'Last < Offset'Last;

   function Checksum (B : Bytes) return U32
   is (Update (0, B))
   with Pre => B'Last < Offset'Last;
end Core.Crc;
