--  A zero byte into the register of CRC-32C, bit by bit (reflected, polynomial 16#82F63B78#). Its definition is in the
--  body: the units above see it only through the lemmas, so that the provers do not take it apart into bits.
with Core.Crc.Table_Data;

private package Core.Crc.Zero with SPARK_Mode, Pure is
   function Z (R : U32) return U32
   with Ghost;

   procedure Lemma_Z_Lin (A, B : U32)
   with Ghost, Always_Terminates, Post => Z (A xor B) = (Z (A) xor Z (B));

   --  The bits above the low byte only shift through Z.
   procedure Lemma_Z_Split (R : U32)
   with Ghost, Always_Terminates, Post => Z (R) = (Z (R and 16#FF#) xor (R / 2**8));

   procedure Lemma_Table0
   with Ghost, Always_Terminates, Post => (for all B in Byte => Z (U32 (B)) = Table_Data.Table (0, B));
end Core.Crc.Zero;
