with Core.Crc.Table_Data;
with Core.Crc.Zero;

package body Core.Crc.Tables with SPARK_Mode is
   procedure Lemma_T (K : Slot; B : Byte)
   with
     Ghost,
     Always_Terminates,
     Subprogram_Variant => (Decreases => K),
     Post               => Table_Data.Table (K, B) = Bits.Zn (K + 1, U32 (B));

   procedure Lemma_T (K : Slot; B : Byte) is
      P : U32;
   begin
      Zero.Lemma_Table0;
      Table_Data.Lemma_Rel;
      Bits.Lemma_Zn_Next (K, U32 (B));
      if K > 0 then
         Lemma_T (K - 1, B);
         P := Table_Data.Table (K - 1, B);
         Zero.Lemma_Z_Split (P);
         pragma Assert (Table_Data.Table (0, Byte (P and 16#FF#)) = Zero.Z (P and 16#FF#));
         pragma Assert (Table_Data.Table (K, B) = Zero.Z (P));
         pragma Assert (P = Bits.Zn (K, U32 (B)));
         pragma Assert (Bits.Zn (K + 1, U32 (B)) = Zero.Z (Bits.Zn (K, U32 (B))));
      else
         pragma Assert (Table_Data.Table (0, B) = Zero.Z (U32 (B)));
         pragma Assert (Bits.Zn (1, U32 (B)) = Zero.Z (Bits.Zn (0, U32 (B))));
         pragma Assert (Bits.Zn (0, U32 (B)) = U32 (B));
      end if;
   end Lemma_T;

   function T (K : Slot; B : Byte) return U32 is
   begin
      Lemma_T (K, B);
      return Table_Data.Table (K, B);
   end T;
end Core.Crc.Tables;
