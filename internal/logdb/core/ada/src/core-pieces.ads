with Core.Failures;
with Core.Uvs;
with Core.Varint;

--  The pieces that the record bodies (ops.go) and the checkpoint bodies (checkpoint.go) are made of: a table number, a
--  key, a value, a hash and an object size. A view says whether the piece is at P and what it holds, from the bytes; a
--  reader finds out and says why not, as the decoder of Go does; a lemma says that the bytes of an encoding are read as
--  what they encode (the encoders are in the units that write ops and checkpoints, which end their postconditions with
--  the views).
package Core.Pieces with SPARK_Mode, Pure is
   use Core.Uvs;
   use type Failures.Reason;

   Max_Key   : constant := 4096;
   Hash_Size : constant := 32;
   Max_U32   : constant U64 := 2**32 - 1;
   Max_I64   : constant U64 := 2**63 - 1;

   function In_Buf (B : Bytes; P : Offset) return Boolean
   is (B'Last < Max_Len and then P >= B'First and then P <= B'Last + 1);

   --  The position after the uvarint at P (P, if there is none).
   function Uv_Next (B : Bytes; P : Offset) return Offset
   is (P + Uv_Len (B, P))
   with Pre => In_Buf (B, P), Post => Uv_Next'Result <= B'Last + 1;

   ----------------------------------------------------------------------------------------------------------------
   --  A table number: a uvarint from 1 to 2^32 - 1.

   function Tbl_Ok (B : Bytes; P : Offset) return Boolean
   is (Uv_Ok (B, P) and then Uv_Val (B, P) >= 1 and then Uv_Val (B, P) <= Max_U32)
   with Pre => In_Buf (B, P);

   function Tbl_Next (B : Bytes; P : Offset) return Offset
   is (P + Uv_Len (B, P))
   with Pre => In_Buf (B, P), Post => Tbl_Next'Result <= B'Last + 1;

   ----------------------------------------------------------------------------------------------------------------
   --  A key: its length as a uvarint of at most 4096, and the bytes.

   function Key_Ok (B : Bytes; P : Offset) return Boolean
   is (Uv_Ok (B, P)
       and then Uv_Cap (B, P) <= Max_Key
       and then Uv_Cap (B, P) <= B'Last + 1 - (P + Uv_Len (B, P)))
   with Pre => In_Buf (B, P);

   --  Where the bytes of the key are, and how many.
   function Key_Off (B : Bytes; P : Offset) return Offset
   is (P + Uv_Len (B, P))
   with Pre => In_Buf (B, P);

   function Key_Len (B : Bytes; P : Offset) return Offset
   is (if Key_Ok (B, P) then Uv_Cap (B, P) else 0)
   with Pre => In_Buf (B, P);

   function Key_Next (B : Bytes; P : Offset) return Offset
   is (Key_Off (B, P) + Key_Len (B, P))
   with Pre => In_Buf (B, P), Post => Key_Next'Result <= B'Last + 1;

   ----------------------------------------------------------------------------------------------------------------
   --  A value: the envelope 0 (plain), the length as a uvarint, and the bytes.

   function Val_Ok (B : Bytes; P : Offset) return Boolean
   is (P <= B'Last
       and then B (P) = 0
       and then Uv_Ok (B, P + 1)
       and then Uv_Cap (B, P + 1) <= B'Last + 1 - (P + 1 + Uv_Len (B, P + 1)))
   with Pre => In_Buf (B, P);

   function Val_Off (B : Bytes; P : Offset) return Offset
   is (if P <= B'Last then P + 1 + Uv_Len (B, P + 1) else P)
   with Pre => In_Buf (B, P);

   function Val_Len (B : Bytes; P : Offset) return Offset
   is (if Val_Ok (B, P) then Uv_Cap (B, P + 1) else 0)
   with Pre => In_Buf (B, P);

   function Val_Next (B : Bytes; P : Offset) return Offset
   is (Val_Off (B, P) + Val_Len (B, P))
   with Pre => In_Buf (B, P), Post => Val_Next'Result <= B'Last + 1;

   ----------------------------------------------------------------------------------------------------------------
   --  A hash: 32 bytes. An object size: a uvarint of at most 2^63 - 1.

   function Hash_Ok (B : Bytes; P : Offset) return Boolean
   is (B'Last + 1 - P >= Hash_Size)
   with Pre => In_Buf (B, P);

   function Hash_Next (B : Bytes; P : Offset) return Offset
   is (if Hash_Ok (B, P) then P + Hash_Size else P)
   with Pre => In_Buf (B, P), Post => Hash_Next'Result <= B'Last + 1;

   function Siz_Ok (B : Bytes; P : Offset) return Boolean
   is (Uv_Ok (B, P) and then Uv_Val (B, P) <= Max_I64)
   with Pre => In_Buf (B, P);

   function Siz_Next (B : Bytes; P : Offset) return Offset
   is (P + Uv_Len (B, P))
   with Pre => In_Buf (B, P), Post => Siz_Next'Result <= B'Last + 1;

   ----------------------------------------------------------------------------------------------------------------
   --  The encoding of a piece is read as that piece.

   procedure Lemma_Tbl_Complete (B : Bytes; P : Offset; T : U32)
   with
     Ghost,
     Pre  =>
       B'Last < Max_Len
       and then P >= B'First
       and then P <= B'Last
       and then T /= 0
       and then Varint.Encodes (B, P, U64 (T)),
     Post =>
       Tbl_Ok (B, P)
       and then Uv_Val (B, P) = U64 (T)
       and then Tbl_Next (B, P) = P + Varint.Length (U64 (T));

   procedure Lemma_Key_Complete (B : Bytes; P : Offset; L : Offset)
   with
     Ghost,
     Pre  =>
       B'Last < Max_Len
       and then P >= B'First
       and then P <= B'Last
       and then L <= Max_Key
       and then Varint.Encodes (B, P, U64 (L))
       and then L <= B'Last + 1 - (P + Varint.Length (U64 (L))),
     Post =>
       Key_Ok (B, P)
       and then Key_Len (B, P) = L
       and then Key_Off (B, P) = P + Varint.Length (U64 (L))
       and then Key_Next (B, P) = P + Varint.Length (U64 (L)) + L;

   procedure Lemma_Val_Complete (B : Bytes; P : Offset; L : Offset)
   with
     Ghost,
     Pre  =>
       B'Last < Max_Len
       and then P >= B'First
       and then P <= B'Last
       and then B (P) = 0
       and then P < B'Last
       and then Varint.Encodes (B, P + 1, U64 (L))
       and then L <= B'Last + 1 - (P + 1 + Varint.Length (U64 (L))),
     Post =>
       Val_Ok (B, P)
       and then Val_Len (B, P) = L
       and then Val_Off (B, P) = P + 1 + Varint.Length (U64 (L))
       and then Val_Next (B, P) = P + 1 + Varint.Length (U64 (L)) + L;

   --  The length of a key or of a value that is read is its number.
   procedure Lemma_Key_Val (B : Bytes; P : Offset)
   with
     Ghost,
     Pre  => In_Buf (B, P) and then Key_Ok (B, P),
     Post => Uv_Val (B, P) = U64 (Key_Len (B, P));

   procedure Lemma_Val_Val (B : Bytes; P : Offset)
   with
     Ghost,
     Pre  => In_Buf (B, P) and then Val_Ok (B, P),
     Post => Uv_Val (B, P + 1) = U64 (Val_Len (B, P));

   procedure Lemma_Siz_Complete (B : Bytes; P : Offset; S : U64)
   with
     Ghost,
     Pre  =>
       B'Last < Max_Len
       and then P >= B'First
       and then P <= B'Last
       and then S <= Max_I64
       and then Varint.Encodes (B, P, S),
     Post =>
       Siz_Ok (B, P) and then Uv_Val (B, P) = S and then Siz_Next (B, P) = P + Varint.Length (S);

   ----------------------------------------------------------------------------------------------------------------
   --  The readers. Eof is the reason when B ends inside the piece. V is the number that the piece holds (the table,
   --  the length of the key or of the value, the size); A1 is the number that goes with the reason, if there is one.

   type Piece is record
      Why  : Failures.Reason;
      A1   : U64;
      V    : U64;
      Len  : Offset;
      Next : Offset;
   end record;

   procedure Read_Tbl (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece)
   with
     Pre  => In_Buf (B, P) and then Eof /= Failures.None and then Eof /= Failures.Bad_Uvarint,
     Post =>
       (R.Why = Failures.None) = Tbl_Ok (B, P)
       and then (if R.Why = Failures.None then R.V = Uv_Val (B, P) and then R.Next = Tbl_Next (B, P) else R.Next = P)
       and then R.Next <= B'Last + 1;

   procedure Read_Key (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece)
   with
     Pre  => In_Buf (B, P) and then Eof /= Failures.None and then Eof /= Failures.Bad_Uvarint,
     Post =>
       (R.Why = Failures.None) = Key_Ok (B, P)
       and then (if R.Why = Failures.None
                 then
                   R.V = Uv_Val (B, P)
                   and then R.Len = Key_Len (B, P)
                   and then R.Next = Key_Next (B, P)
                 else R.Next = P)
       and then R.Next <= B'Last + 1;

   procedure Read_Val (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece)
   with
     Pre  => In_Buf (B, P) and then Eof /= Failures.None and then Eof /= Failures.Bad_Uvarint,
     Post =>
       (R.Why = Failures.None) = Val_Ok (B, P)
       and then (if R.Why = Failures.None
                 then
                   R.V = Uv_Val (B, P + 1)
                   and then R.Len = Val_Len (B, P)
                   and then R.Next = Val_Next (B, P)
                 else R.Next = P)
       and then R.Next <= B'Last + 1;

   procedure Read_Siz (B : Bytes; P : Offset; Eof : Failures.Reason; R : out Piece)
   with
     Pre  => In_Buf (B, P) and then Eof /= Failures.None and then Eof /= Failures.Bad_Uvarint,
     Post =>
       (R.Why = Failures.None) = Siz_Ok (B, P)
       and then (if R.Why = Failures.None then R.V = Uv_Val (B, P) and then R.Next = Siz_Next (B, P) else R.Next = P)
       and then R.Next <= B'Last + 1;
end Core.Pieces;
