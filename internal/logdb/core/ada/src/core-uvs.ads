with Core.Failures;
with Core.Ranges;
with Core.Varint;

--  The view of the uvarints in a buffer that the decoders of the record body and of the checkpoint body use. The
--  functions are defined in the body from Core.Varint.Decode and are not visible to the other units, which see them
--  only through the lemmas: that keeps the provers from unfolding the decoder at every use.
package Core.Uvs with SPARK_Mode, Pure is
   use type Failures.Reason;

   --  An encoding that the engine writes (ops.go's uvarint accepts it) starts at P. P may be past the end of B.
   function Uv_Ok (B : Bytes; P : Offset) return Boolean
   with Pre => B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1;

   --  A length that a decoder compares with what is left of the buffer: V as an Offset, or 2^61 + 1 if it is more than
   --  2^61. The provers see only the Offset arithmetic then.
   function Cap_Of (V : U64) return Offset
   is (if V <= 2**61 then Offset (V) else 2**61 + 1);

   --  Its value, and its length in bytes; 0 and 0 if there is none.
   function Uv_Val (B : Bytes; P : Offset) return U64
   with Pre => B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1;

   function Uv_Cap (B : Bytes; P : Offset) return Offset
   with Pre => B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1;

   function Uv_Len (B : Bytes; P : Offset) return Offset
   with
     Pre  => B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1,
     Post => Uv_Len'Result <= 10 and then P + Uv_Len'Result <= B'Last + 1;

   --  An encoding that is there is the encoding of its value, and lies in B.
   procedure Lemma_Uv_Sound (B : Bytes; P : Offset)
   with
     Ghost,
     Pre  => B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1,
     Post =>
       (if Uv_Ok (B, P)
        then
          Uv_Len (B, P) = Varint.Length (Uv_Val (B, P))
          and then Varint.Encodes (B, P, Uv_Val (B, P))
        else Uv_Val (B, P) = 0 and then Uv_Len (B, P) = 0);

   procedure Lemma_Uv_Cap (B : Bytes; P : Offset)
   with
     Ghost,
     Pre  => B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1,
     Post => Uv_Cap (B, P) = Cap_Of (Uv_Val (B, P));

   --  The encoding of W is read as W.
   procedure Lemma_Uv_Complete (B : Bytes; P : Offset; W : U64)
   with
     Ghost,
     Pre  =>
       B'Last < Max_Len
       and then P >= B'First
       and then P <= B'Last
       and then Varint.Encodes (B, P, W),
     Post =>
       Uv_Ok (B, P)
       and then Uv_Val (B, P) = W
       and then Uv_Len (B, P) = Varint.Length (W)
       and then Uv_Cap (B, P) = Cap_Of (W);

   --  Encodings that read as the same value are the same bytes.
   procedure Lemma_Uv_Same (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       A'Last < Max_Len
       and then B'Last < Max_Len
       and then AP >= A'First
       and then AP <= A'Last + 1
       and then BP >= B'First
       and then BP <= B'Last + 1
       and then Uv_Ok (A, AP)
       and then Uv_Ok (B, BP)
       and then Uv_Val (A, AP) = Uv_Val (B, BP),
     Post =>
       Uv_Len (A, AP) = Uv_Len (B, BP) and then Ranges.Same (A, AP, B, BP, Uv_Len (A, AP));

   --  Reads the uvarint at P; Eof is the reason when B ends inside it. V and Next are the value and the position
   --  after it, or 0 and P if there is none.
   procedure Read_Uv
     (B : Bytes; P : Offset; Eof : Failures.Reason; V : out U64; Next : out Offset; Why : out Failures.Reason)
   with
     Pre  =>
       B'Last < Max_Len
       and then P >= B'First
       and then P <= B'Last + 1
       and then Eof /= Failures.None
       and then Eof /= Failures.Bad_Uvarint,
     Post =>
       (Why = Failures.None) = Uv_Ok (B, P)
       and then V = Uv_Val (B, P)
       and then Next = P + Uv_Len (B, P)
       and then Next <= B'Last + 1
       and then (Why = Failures.None or else Why = Eof or else Why = Failures.Bad_Uvarint);
end Core.Uvs;
