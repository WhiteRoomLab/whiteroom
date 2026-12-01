package body Core.Pieces with SPARK_Mode is
   procedure Fail (R : out Piece; P : Offset; Why : Failures.Reason; A1 : U64 := 0)
   with Post => R = Piece'(Why => Why, A1 => A1, V => 0, Len => 0, Next => P);

   procedure Fail (R : out Piece; P : Offset; Why : Failures.Reason; A1 : U64 := 0) is
   begin
      R := (Why => Why, A1 => A1, V => 0, Len => 0, Next => P);
   end Fail;

   procedure Lemma_Tbl_Complete (B : Bytes; P : Offset; T : U32) is
   begin
      Lemma_Uv_Complete (B, P, U64 (T));
   end Lemma_Tbl_Complete;

   procedure Lemma_Key_Complete (B : Bytes; P : Offset; L : Offset) is
   begin
      Lemma_Uv_Complete (B, P, U64 (L));
   end Lemma_Key_Complete;

   procedure Lemma_Val_Complete (B : Bytes; P : Offset; L : Offset) is
   begin
      Lemma_Uv_Complete (B, P + 1, U64 (L));
   end Lemma_Val_Complete;

   procedure Lemma_Key_Val (B : Bytes; P : Offset) is
   begin
      Lemma_Uv_Cap (B, P);
   end Lemma_Key_Val;

   procedure Lemma_Val_Val (B : Bytes; P : Offset) is
   begin
      Lemma_Uv_Cap (B, P + 1);
   end Lemma_Val_Val;

   procedure Lemma_Siz_Complete (B : Bytes; P : Offset; S : U64) is
   begin
      Lemma_Uv_Complete (B, P, S);
   end Lemma_Siz_Complete;

   procedure Read_Tbl (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece) is
      V    : U64;
      Next : Offset;
      Why  : Failures.Reason;
   begin
      Read_Uv (B, P, Eof, V, Next, Why);
      if Why /= Failures.None then
         Fail (R, P, Why);
      elsif V = 0 or else V > Max_U32 then
         Fail (R, P, Failures.Invalid_Table, V);
      else
         R := (Why => Failures.None, A1 => 0, V => V, Len => 0, Next => Next);
      end if;
   end Read_Tbl;

   procedure Read_Key (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece) is
      V    : U64;
      Next : Offset;
      Why  : Failures.Reason;
   begin
      Read_Uv (B, P, Eof, V, Next, Why);
      Lemma_Uv_Cap (B, P);
      if Why /= Failures.None then
         Fail (R, P, Why);
      elsif Cap_Of (V) > Max_Key then
         Fail (R, P, Failures.Key_Too_Long, V);
      elsif Cap_Of (V) > B'Last + 1 - Next then
         Fail (R, P, Eof);
      else
         R := (Why => Failures.None, A1 => 0, V => V, Len => Cap_Of (V), Next => Next + Cap_Of (V));
      end if;
   end Read_Key;

   procedure Read_Val (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece) is
      V    : U64;
      Next : Offset;
      Why  : Failures.Reason;
   begin
      if P > B'Last then
         Fail (R, P, Eof);
      elsif B (P) = 1 then
         Fail (R, P, Failures.Sealed_Envelope);
      elsif B (P) /= 0 then
         Fail (R, P, Failures.Unknown_Envelope, U64 (B (P)));
      else
         Read_Uv (B, P + 1, Eof, V, Next, Why);
         Lemma_Uv_Cap (B, P + 1);
         if Why /= Failures.None then
            Fail (R, P, Why);
         elsif Cap_Of (V) > B'Last + 1 - Next then
            Fail (R, P, Eof);
         else
            R := (Why => Failures.None, A1 => 0, V => V, Len => Cap_Of (V), Next => Next + Cap_Of (V));
         end if;
      end if;
   end Read_Val;

   procedure Read_Siz (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece) is
      V    : U64;
      Next : Offset;
      Why  : Failures.Reason;
   begin
      Read_Uv (B, P, Eof, V, Next, Why);
      if Why /= Failures.None then
         Fail (R, P, Why);
      elsif V > Max_I64 then
         Fail (R, P, Failures.Bad_Object_Size, V);
      else
         R := (Why => Failures.None, A1 => 0, V => V, Len => 0, Next => Next);
      end if;
   end Read_Siz;
end Core.Pieces;
