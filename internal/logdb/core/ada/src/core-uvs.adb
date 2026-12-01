
package body Core.Uvs with SPARK_Mode is
   use Core.Varint;

   function Uv_Ok (B : Bytes; P : Offset) return Boolean
   is (Decode (B, P).R = Ok);

   function Uv_Val (B : Bytes; P : Offset) return U64
   is (Decode (B, P).V);

   function Uv_Cap (B : Bytes; P : Offset) return Offset
   is (Cap_Of (Decode (B, P).V));

   function Uv_Len (B : Bytes; P : Offset) return Offset
   is (if Decode (B, P).R = Ok then Decode (B, P).N else 0);

   procedure Lemma_Uv_Sound (B : Bytes; P : Offset) is
   begin
      null;
   end Lemma_Uv_Sound;

   procedure Lemma_Uv_Cap (B : Bytes; P : Offset) is
   begin
      pragma Assert (Uv_Val (B, P) = Decode (B, P).V);
      pragma Assert (Uv_Cap (B, P) = Cap_Of (Decode (B, P).V));
   end Lemma_Uv_Cap;

   procedure Lemma_Uv_Complete (B : Bytes; P : Offset; W : U64) is
   begin
      Lemma_Decode_Encoded (B, P, W);
      pragma Assert (Uv_Val (B, P) = W);
      Lemma_Uv_Cap (B, P);
   end Lemma_Uv_Complete;

   procedure Lemma_Uv_Same (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      V : constant U64 := Uv_Val (A, AP);
      L : constant Offset := Uv_Len (A, AP);
   begin
      pragma Assert (Encodes (A, AP, V));
      pragma Assert (Encodes (B, BP, V));
      pragma Assert (L = Length (V));
      for J in AP .. AP + L - 1 loop
         pragma Loop_Invariant (for all I in Offset range AP .. J - 1 => A (I) = B (I - AP + BP));
         pragma Assert (A (AP + (J - AP)) = Group (V, J - AP));
         pragma Assert (B (BP + (J - AP)) = Group (V, J - AP));
      end loop;
   end Lemma_Uv_Same;

   procedure Read_Uv
     (B : Bytes; P : Offset; Eof : Failures.Reason; V : out U64; Next : out Offset; Why : out Failures.Reason)
   is
      D : constant Decoded := Decode (B, P);
   begin
      case D.R is
         when Ok =>
            V := D.V;
            Next := P + D.N;
            Why := Failures.None;

         when Short =>
            V := 0;
            Next := P;
            Why := Eof;

         when Bad =>
            V := 0;
            Next := P;
            Why := Failures.Bad_Uvarint;
      end case;
   end Read_Uv;
end Core.Uvs;
