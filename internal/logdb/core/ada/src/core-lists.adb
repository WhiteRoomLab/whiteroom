package body Core.Lists with SPARK_Mode is
   function Group_Start (S : Seg_List; Hi : Offset) return Offset is
      Lo : Offset := Hi - 1;
   begin
      while Lo > 0 and then S (Lo - 1).Gen = S (Hi - 1).Gen loop
         pragma Loop_Invariant (Lo < Hi);
         pragma Loop_Invariant (for all I in Lo .. Hi - 1 => S (I).Gen = S (Hi - 1).Gen);
         pragma Loop_Variant (Decreases => Lo);
         Lo := Lo - 1;
      end loop;
      return Lo;
   end Group_Start;

   function Up_To (S : Seg_List; Lo : Offset; Hi : Offset; Last : U64) return Offset is
      K : Offset := 0;
   begin
      while K < Hi - Lo and then S (Lo + K).Index <= Last loop
         pragma Loop_Invariant (K <= Hi - Lo);
         pragma Loop_Invariant (for all J in 0 .. K - 1 => S (Lo + J).Index <= Last);
         pragma Loop_Variant (Increases => K);
         K := K + 1;
      end loop;
      return K;
   end Up_To;

   procedure Before_Gap (S : Seg_List; Lo : Offset; Count : Offset; Kept : out Offset; Gap : out U64) is
   begin
      Kept := 0;
      Gap := 0;
      while Kept < Count and then S (Lo + Kept).Index = U64 (Kept) + 1 loop
         pragma Loop_Invariant (Kept <= Count);
         pragma Loop_Invariant (for all K in 0 .. Kept - 1 => S (Lo + K).Index = U64 (K) + 1);
         pragma Loop_Variant (Increases => Kept);
         Kept := Kept + 1;
      end loop;
      if Kept < Count then
         Gap := U64 (Kept) + 1;
      end if;
   end Before_Gap;
end Core.Lists;
