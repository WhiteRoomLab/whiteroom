package Core.Crc with SPARK_Mode, Pure is
   --  CRC-32C of B from C, by the reference model (bit by bit, polynomial 16#82F63B78#). Its definition is in the
   --  body, out of sight of the units that use it.
   function Model (C : U32; B : Bytes) return U32
   with Ghost, Pre => B'Last < Offset'Last;

   --  Two byte strings with the same elements, whatever their bounds, have the same CRC.
   procedure Lemma_Model_Equal (C : U32; A, B : Bytes)
   with
     Ghost,
     Always_Terminates,
     Pre  =>
       A'Last < Offset'Last
       and then B'Last < Offset'Last
       and then A'Length = B'Length
       and then (for all K in Offset range 0 .. A'Length - 1 => A (A'First + K) = B (B'First + K)),
     Post => Model (C, A) = Model (C, B);

   --  CRC-32C (Castagnoli) as hash/crc32.Update computes it: the initial value C is the result of an earlier call.
   function Update (C : U32; B : Bytes) return U32
   with Pre => B'Last < Offset'Last, Post => Update'Result = Model (C, B);

   --  Update in software only: slicing-by-8. Update uses the hardware for big buffers (Core.Crc.Hw).
   function Update_Soft (C : U32; B : Bytes) return U32
   with Pre => B'Last < Offset'Last, Post => Update_Soft'Result = Model (C, B);

   function Checksum (B : Bytes) return U32
   is (Update (0, B))
   with Pre => B'Last < Offset'Last;
end Core.Crc;
