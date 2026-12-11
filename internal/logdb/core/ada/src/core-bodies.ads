with Core.Failures;
with Core.Pieces;
with Core.Ranges;
with Core.Uvs;
with Core.Varint;

--  The body of a record (ops.go and go_codec.go): the type and the sequence number, then, by the type, the ops of a
--  commit, the part and the ops of a base, or the five counts that end a base. An op has a code and, by it, a table, a
--  key, a value, a hash, a size or an event; the pieces are in Core.Pieces.
--
--  A view says, from the bytes, whether an op is at Pos and what it is; a reader finds out and says why not as the
--  decoder of Go does, in its order; an encoder writes an op and ends with the view (the proof that its bytes are
--  read as that op) and with the bytes that it was given. The reasons are not in the postconditions: the differential
--  tests compare them.
package Core.Bodies with SPARK_Mode, Pure is
   use Core.Pieces;
   use Core.Uvs;
   use type Failures.Reason;

   Min_Body : constant := 9;

   Code_Put    : constant := 1;
   Code_Delete : constant := 2;
   Code_Inline : constant := 3;
   Code_File   : constant := 4;
   Code_Event  : constant := 5;

   --  An op that is read or written. What the code does not use is 0.
   type Op is record
      Code      : Byte;
      Table     : U32;
      Key_Len   : Offset;
      Value_Len : Offset;
      Size      : U64;
      Number    : U64;
      Seq       : U64;
   end record;

   Null_Op : constant Op := (Code => 0, Table => 0, Key_Len => 0, Value_Len => 0, Size => 0, Number => 0, Seq => 0);

   --  The op that an encoder can write: a code, and what the code uses.
   function Op_Valid (O : Op) return Boolean
   is (case O.Code is
         when Code_Put    =>
           O.Table /= 0
           and then O.Key_Len <= Max_Key
           and then O.Value_Len <= Max_Len
           and then O.Size = 0
           and then O.Number = 0
           and then O.Seq = 0,
         when Code_Delete =>
           O.Table /= 0
           and then O.Key_Len <= Max_Key
           and then O.Value_Len = 0
           and then O.Size = 0
           and then O.Number = 0
           and then O.Seq = 0,
         when Code_Inline =>
           O.Table = 0
           and then O.Key_Len = 0
           and then O.Value_Len <= Max_Len
           and then O.Size = 0
           and then O.Number = 0
           and then O.Seq = 0,
         when Code_File   =>
           O.Table = 0
           and then O.Key_Len = 0
           and then O.Value_Len = 0
           and then O.Size <= Max_I64
           and then O.Number = 0
           and then O.Seq = 0,
         when Code_Event  =>
           O.Table = 0 and then O.Key_Len = 0 and then O.Value_Len <= Max_Len and then O.Size = 0,
         when others      => False);

   function Len_Of (V : U64) return Offset
   is (Varint.Length (V));

   --  The length of the encoding of an op.
   function Op_Size (O : Op) return Offset
   is (case O.Code is
         when Code_Put    =>
           1
           + Len_Of (U64 (O.Table))
           + Len_Of (U64 (O.Key_Len))
           + O.Key_Len
           + 1
           + Len_Of (U64 (O.Value_Len))
           + O.Value_Len,
         when Code_Delete => 1 + Len_Of (U64 (O.Table)) + Len_Of (U64 (O.Key_Len)) + O.Key_Len,
         when Code_Inline => 1 + Hash_Size + 1 + Len_Of (U64 (O.Value_Len)) + O.Value_Len,
         when Code_File   => 1 + Hash_Size + Len_Of (O.Size),
         when others      =>
           1 + Len_Of (O.Number) + Len_Of (O.Seq) + 1 + Len_Of (U64 (O.Value_Len)) + O.Value_Len)
   with Pre => Op_Valid (O);

   --  Where the bytes of the key and of the value are, from the start of the op.
   function Key_Rel (O : Op) return Offset
   is (1 + Len_Of (U64 (O.Table)) + Len_Of (U64 (O.Key_Len)))
   with Pre => Op_Valid (O);

   function Value_Rel (O : Op) return Offset
   is (case O.Code is
         when Code_Put    => Key_Rel (O) + O.Key_Len + 1 + Len_Of (U64 (O.Value_Len)),
         when Code_Inline => 1 + Hash_Size + 1 + Len_Of (U64 (O.Value_Len)),
         when Code_Event  => 1 + Len_Of (O.Number) + Len_Of (O.Seq) + 1 + Len_Of (U64 (O.Value_Len)),
         when others      => 0)
   with Pre => Op_Valid (O);

   ----------------------------------------------------------------------------------------------------------------
   --  The views. Pos is where the op starts. A view that is not Op_Ok has no meaning.

   function Can_Read (B : Bytes; Pos : Offset) return Boolean
   is (B'Last < Max_Len and then Pos >= B'First and then Pos <= B'Last);

   --  put: the table, the key and the value, which follow the code; delete: the table and the key.
   function Key_At (B : Bytes; Pos : Offset) return Offset
   is (Tbl_Next (B, Pos + 1))
   with Pre => Can_Read (B, Pos);

   function Put_Val_At (B : Bytes; Pos : Offset) return Offset
   is (Key_Next (B, Key_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   function Put_Ok (B : Bytes; Pos : Offset) return Boolean
   is (Tbl_Ok (B, Pos + 1) and then Key_Ok (B, Key_At (B, Pos)) and then Val_Ok (B, Put_Val_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   function Put_Of (B : Bytes; Pos : Offset) return Op
   is (Op'
         (Code      => Code_Put,
          Table     => U32 (Uv_Val (B, Pos + 1) and Max_U32),
          Key_Len   => Key_Len (B, Key_At (B, Pos)),
          Value_Len => Val_Len (B, Put_Val_At (B, Pos)),
          Size      => 0,
          Number    => 0,
          Seq       => 0))
   with Pre => Can_Read (B, Pos);

   function Put_Next (B : Bytes; Pos : Offset) return Offset
   is (Val_Next (B, Put_Val_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   function Del_Ok (B : Bytes; Pos : Offset) return Boolean
   is (Tbl_Ok (B, Pos + 1) and then Key_Ok (B, Key_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   function Del_Of (B : Bytes; Pos : Offset) return Op
   is (Op'
         (Code      => Code_Delete,
          Table     => U32 (Uv_Val (B, Pos + 1) and Max_U32),
          Key_Len   => Key_Len (B, Key_At (B, Pos)),
          Value_Len => 0,
          Size      => 0,
          Number    => 0,
          Seq       => 0))
   with Pre => Can_Read (B, Pos);

   function Del_Next (B : Bytes; Pos : Offset) return Offset
   is (Key_Next (B, Key_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   --  inline: the hash and the value; file: the hash and the size.
   function Hash_End (Pos : Offset) return Offset
   is (Pos + 1 + Hash_Size)
   with Pre => Pos <= Max_Len;

   function Inl_Ok (B : Bytes; Pos : Offset) return Boolean
   is (Hash_Ok (B, Pos + 1) and then Val_Ok (B, Hash_End (Pos)))
   with Pre => Can_Read (B, Pos);

   function Inl_Of (B : Bytes; Pos : Offset) return Op
   is (Op'
         (Code      => Code_Inline,
          Table     => 0,
          Key_Len   => 0,
          Value_Len => Val_Len (B, Hash_End (Pos)),
          Size      => 0,
          Number    => 0,
          Seq       => 0))
   with Pre => Can_Read (B, Pos) and then Hash_Ok (B, Pos + 1);

   function Inl_Next (B : Bytes; Pos : Offset) return Offset
   is (Val_Next (B, Hash_End (Pos)))
   with Pre => Can_Read (B, Pos) and then Hash_Ok (B, Pos + 1);

   function Fil_Ok (B : Bytes; Pos : Offset) return Boolean
   is (Hash_Ok (B, Pos + 1) and then Siz_Ok (B, Hash_End (Pos)))
   with Pre => Can_Read (B, Pos);

   function Fil_Of (B : Bytes; Pos : Offset) return Op
   is (Op'
         (Code      => Code_File,
          Table     => 0,
          Key_Len   => 0,
          Value_Len => 0,
          Size      => Uv_Val (B, Hash_End (Pos)),
          Number    => 0,
          Seq       => 0))
   with Pre => Can_Read (B, Pos) and then Hash_Ok (B, Pos + 1);

   function Fil_Next (B : Bytes; Pos : Offset) return Offset
   is (Siz_Next (B, Hash_End (Pos)))
   with Pre => Can_Read (B, Pos) and then Hash_Ok (B, Pos + 1);

   --  event: the number, the sequence number and the value.
   function Evt_Seq_At (B : Bytes; Pos : Offset) return Offset
   is (Pos + 1 + Uv_Len (B, Pos + 1))
   with Pre => Can_Read (B, Pos);

   function Evt_Val_At (B : Bytes; Pos : Offset) return Offset
   is (Evt_Seq_At (B, Pos) + Uv_Len (B, Evt_Seq_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   function Evt_Ok (B : Bytes; Pos : Offset) return Boolean
   is (Uv_Ok (B, Pos + 1) and then Uv_Ok (B, Evt_Seq_At (B, Pos)) and then Val_Ok (B, Evt_Val_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   function Evt_Of (B : Bytes; Pos : Offset) return Op
   is (Op'
         (Code      => Code_Event,
          Table     => 0,
          Key_Len   => 0,
          Value_Len => Val_Len (B, Evt_Val_At (B, Pos)),
          Size      => 0,
          Number    => Uv_Val (B, Pos + 1),
          Seq       => Uv_Val (B, Evt_Seq_At (B, Pos))))
   with Pre => Can_Read (B, Pos);

   function Evt_Next (B : Bytes; Pos : Offset) return Offset
   is (Val_Next (B, Evt_Val_At (B, Pos)))
   with Pre => Can_Read (B, Pos);

   --  Any code.
   function Op_Ok (B : Bytes; Pos : Offset) return Boolean
   is (Pos <= B'Last
       and then (case B (Pos) is
                   when Code_Put    => Put_Ok (B, Pos),
                   when Code_Delete => Del_Ok (B, Pos),
                   when Code_Inline => Inl_Ok (B, Pos),
                   when Code_File   => Fil_Ok (B, Pos),
                   when Code_Event  => Evt_Ok (B, Pos),
                   when others      => False))
   with Pre => In_Buf (B, Pos);

   function Op_Of (B : Bytes; Pos : Offset) return Op
   is (case B (Pos) is
         when Code_Put    => Put_Of (B, Pos),
         when Code_Delete => Del_Of (B, Pos),
         when Code_Inline => Inl_Of (B, Pos),
         when Code_File   => Fil_Of (B, Pos),
         when Code_Event  => Evt_Of (B, Pos),
         when others      => Null_Op)
   with Pre => Can_Read (B, Pos) and then Op_Ok (B, Pos), Post => Op_Valid (Op_Of'Result);

   function Op_Next (B : Bytes; Pos : Offset) return Offset
   is (case B (Pos) is
         when Code_Put    => Put_Next (B, Pos),
         when Code_Delete => Del_Next (B, Pos),
         when Code_Inline => Inl_Next (B, Pos),
         when Code_File   => Fil_Next (B, Pos),
         when Code_Event  => Evt_Next (B, Pos),
         when others      => Pos)
   with
     Pre  => Can_Read (B, Pos) and then Op_Ok (B, Pos),
     Post => Op_Next'Result > Pos and then Op_Next'Result <= B'Last + 1;

   --  The positions of the bytes of the key, the value and the hash of the op that is read.
   function Op_Key_Off (B : Bytes; Pos : Offset) return Offset
   is (Key_Off (B, Key_At (B, Pos)))
   with Pre => Can_Read (B, Pos) and then Op_Ok (B, Pos);

   function Op_Value_Off (B : Bytes; Pos : Offset) return Offset
   is (case B (Pos) is
         when Code_Put    => Val_Off (B, Put_Val_At (B, Pos)),
         when Code_Inline => Val_Off (B, Hash_End (Pos)),
         when Code_Event  => Val_Off (B, Evt_Val_At (B, Pos)),
         when others      => Pos)
   with Pre => Can_Read (B, Pos) and then Op_Ok (B, Pos);

   ----------------------------------------------------------------------------------------------------------------
   --  decodeOps for one op: the code, then the pieces, in the order of Go's decoder. After the first failure nothing is
   --  read: Next is Pos, and O is Null_Op. The reasons of the pieces are those of Go's decoder (ops.go and go_codec.go;
   --  Eof is "truncated op").

   procedure Read_Op (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   with
     Pre  => In_Buf (B, Pos),
     Post =>
       (Why = Failures.None) = Op_Ok (B, Pos)
       and then (if Why = Failures.None
                 then
                   O = Op_Of (B, Pos)
                   and then Next = Op_Next (B, Pos)
                   and then Next > Pos
                   and then Next <= B'Last + 1
                 else O = Null_Op and then Next = Pos);

   --  appendOps for one op of a code, at Pos in B, which has room for it. Key, Value and Hash are what O says it has:
   --  Key for a put or a delete, Value for a put, an inline object and an event, Hash for an inline and a file object.
   --  The bytes written are read as O (the views), the key, the value and the hash are at the places that the views
   --  say, and the other bytes of B are as they were.

   procedure Put_Put
     (B        : in out Bytes;
      Pos      : Offset;
      O        : Op;
      Key      : Bytes;
      Key_From : Offset;
      Value    : Bytes;
      Value_At : Offset;
      N        : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then O.Code = Code_Put
       and then Op_Valid (O)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Op_Size (O) - 1
       and then Key'Last < Max_Len
       and then Value'Last < Max_Len
       and then Key_From >= Key'First
       and then Key_From + O.Key_Len <= Key'Last + 1
       and then Value_At >= Value'First
       and then Value_At + O.Value_Len <= Value'Last + 1,
     Post =>
       N = Op_Size (O)
       and then B (Pos) = Code_Put
       and then Put_Ok (B, Pos)
       and then Put_Of (B, Pos) = O
       and then Put_Next (B, Pos) = Pos + N
       and then Key_Off (B, Key_At (B, Pos)) = Pos + Key_Rel (O)
       and then Val_Off (B, Put_Val_At (B, Pos)) = Pos + Value_Rel (O)
       and then (for all K in Offset range 0 .. O.Key_Len - 1 => B (Pos + Key_Rel (O) + K) = Key (Key_From + K))
       and then (for all K in Offset range 0 .. O.Value_Len - 1 =>
                   B (Pos + Value_Rel (O) + K) = Value (Value_At + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Put_Del
     (B : in out Bytes; Pos : Offset; O : Op; Key : Bytes; Key_From : Offset; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then O.Code = Code_Delete
       and then Op_Valid (O)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Op_Size (O) - 1
       and then Key'Last < Max_Len
       and then Key_From >= Key'First
       and then Key_From + O.Key_Len <= Key'Last + 1,
     Post =>
       N = Op_Size (O)
       and then B (Pos) = Code_Delete
       and then Del_Ok (B, Pos)
       and then Del_Of (B, Pos) = O
       and then Del_Next (B, Pos) = Pos + N
       and then Key_Off (B, Key_At (B, Pos)) = Pos + Key_Rel (O)
       and then (for all K in Offset range 0 .. O.Key_Len - 1 => B (Pos + Key_Rel (O) + K) = Key (Key_From + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Put_Inl
     (B        : in out Bytes;
      Pos      : Offset;
      O        : Op;
      Value    : Bytes;
      Value_At : Offset;
      Hash     : Bytes;
      Hash_At  : Offset;
      N        : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then O.Code = Code_Inline
       and then Op_Valid (O)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Op_Size (O) - 1
       and then Value'Last < Max_Len
       and then Hash'Last < Max_Len
       and then Value_At >= Value'First
       and then Value_At + O.Value_Len <= Value'Last + 1
       and then Hash_At >= Hash'First
       and then Hash_At + Hash_Size <= Hash'Last + 1,
     Post =>
       N = Op_Size (O)
       and then B (Pos) = Code_Inline
       and then Hash_Ok (B, Pos + 1)
       and then Inl_Ok (B, Pos)
       and then Inl_Of (B, Pos) = O
       and then Inl_Next (B, Pos) = Pos + N
       and then Val_Off (B, Hash_End (Pos)) = Pos + Value_Rel (O)
       and then Ranges.Same (B, Pos + 1, Hash, Hash_At, Hash_Size)
       and then (for all K in Offset range 0 .. O.Value_Len - 1 =>
                   B (Pos + Value_Rel (O) + K) = Value (Value_At + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Put_Fil
     (B : in out Bytes; Pos : Offset; O : Op; Hash : Bytes; Hash_At : Offset; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then O.Code = Code_File
       and then Op_Valid (O)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Op_Size (O) - 1
       and then Hash'Last < Max_Len
       and then Hash_At >= Hash'First
       and then Hash_At + Hash_Size <= Hash'Last + 1,
     Post =>
       N = Op_Size (O)
       and then B (Pos) = Code_File
       and then Hash_Ok (B, Pos + 1)
       and then Fil_Ok (B, Pos)
       and then Fil_Of (B, Pos) = O
       and then Fil_Next (B, Pos) = Pos + N
       and then (for all K in Offset range 0 .. Hash_Size - 1 => B (Pos + 1 + K) = Hash (Hash_At + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Put_Evt
     (B : in out Bytes; Pos : Offset; O : Op; Value : Bytes; Value_At : Offset; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then O.Code = Code_Event
       and then Op_Valid (O)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Op_Size (O) - 1
       and then Value'Last < Max_Len
       and then Value_At >= Value'First
       and then Value_At + O.Value_Len <= Value'Last + 1,
     Post =>
       N = Op_Size (O)
       and then B (Pos) = Code_Event
       and then Evt_Ok (B, Pos)
       and then Evt_Of (B, Pos) = O
       and then Evt_Next (B, Pos) = Pos + N
       and then Val_Off (B, Evt_Val_At (B, Pos)) = Pos + Value_Rel (O)
       and then (for all K in Offset range 0 .. O.Value_Len - 1 =>
                   B (Pos + Value_Rel (O) + K) = Value (Value_At + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   --  appendOps for one op, at Pos in B, which has room for it. Key, Value and Hash are what O says it has: Key for a
   --  put or a delete, Value for a put, an inline object and an event, Hash for an inline and a file object. The bytes
   --  written are read as O (the views), and the other bytes of B are as they were; the encoders above say where the
   --  key, the value and the hash are.
   procedure Put_Op (B : in out Bytes; Pos : Offset; O : Op; Key, Value, Hash : Bytes; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then Op_Valid (O)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Op_Size (O) - 1
       and then Key'Last < Max_Len
       and then Value'Last < Max_Len
       and then Hash'Last < Max_Len
       and then Key'First >= 0
       and then Value'First >= 0
       and then Hash'First >= 0
       and then Key'Last + 1 >= Key'First
       and then Value'Last + 1 >= Value'First
       and then Hash'Last + 1 >= Hash'First
       and then (if O.Code = Code_Put or else O.Code = Code_Delete then Key'Length = O.Key_Len)
       and then (if O.Code = Code_Put or else O.Code = Code_Inline or else O.Code = Code_Event
                 then Value'Length = O.Value_Len)
       and then (if O.Code = Code_Inline or else O.Code = Code_File then Hash'Length = Hash_Size),
     Post =>
       N = Op_Size (O)
       and then Op_Ok (B, Pos)
       and then Op_Of (B, Pos) = O
       and then Op_Next (B, Pos) = Pos + N
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   --  Proof 2, the encoding of an op is read as that op, with the bytes at the places that the views say.
   procedure Lemma_Op_Round_Trip (O : Op; Key, Value, Hash : Bytes)
   with
     Ghost,
     Pre =>
       Op_Valid (O)
       and then Op_Size (O) <= Max_Len
       and then Key'Last < Max_Len
       and then Value'Last < Max_Len
       and then Hash'Last < Max_Len
       and then Key'First >= 0
       and then Value'First >= 0
       and then Hash'First >= 0
       and then Key'Last + 1 >= Key'First
       and then Value'Last + 1 >= Value'First
       and then Hash'Last + 1 >= Hash'First
       and then (if O.Code = Code_Put or else O.Code = Code_Delete then Key'Length = O.Key_Len)
       and then (if O.Code = Code_Put or else O.Code = Code_Inline or else O.Code = Code_Event
                 then Value'Length = O.Value_Len)
       and then (if O.Code = Code_Inline or else O.Code = Code_File then Hash'Length = Hash_Size);

   --  Two ops that are read as the same op, with the same bytes of key, value and hash.
   function Unique_Pre (A : Bytes; AP : Offset; B : Bytes; BP : Offset) return Boolean
   is (Can_Read (A, AP)
       and then Can_Read (B, BP)
       and then Op_Ok (A, AP)
       and then Op_Ok (B, BP)
       and then Op_Of (A, AP) = Op_Of (B, BP)
       and then (if A (AP) = Code_Put or else A (AP) = Code_Delete
                 then
                   Ranges.Same
                     (A, Op_Key_Off (A, AP), B, Op_Key_Off (B, BP), Op_Of (A, AP).Key_Len))
       and then (if A (AP) = Code_Put or else A (AP) = Code_Inline or else A (AP) = Code_Event
                 then
                   Ranges.Same
                     (A, Op_Value_Off (A, AP), B, Op_Value_Off (B, BP), Op_Of (A, AP).Value_Len))
       and then (if A (AP) = Code_Inline or else A (AP) = Code_File
                 then Ranges.Same (A, AP + 1, B, BP + 1, Hash_Size)))
   with Ghost;

   function Unique_Post (A : Bytes; AP : Offset; B : Bytes; BP : Offset) return Boolean
   is (Op_Next (A, AP) - AP = Op_Next (B, BP) - BP and then Ranges.Same (A, AP, B, BP, Op_Next (A, AP) - AP))
   with Ghost, Pre => Can_Read (A, AP) and then Can_Read (B, BP) and then Op_Ok (A, AP) and then Op_Ok (B, BP);

   --  Proof 2, ops that are read as the same op, with the same bytes of key, value and hash, are the same bytes.
   procedure Lemma_Op_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with Ghost, Pre => Unique_Pre (A, AP, B, BP), Post => Unique_Post (A, AP, B, BP);

   --  The length of the encoding of the op that is read is what the view says.
   procedure Lemma_Op_Size (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => Can_Read (B, Pos) and then Op_Ok (B, Pos),
     Post => Op_Size (Op_Of (B, Pos)) = Op_Next (B, Pos) - Pos and then Op_Size (Op_Of (B, Pos)) <= Max_Len;

   --  Proof 2, an op that is read is written again as the same bytes.
   procedure Lemma_Op_Reencode (B : Bytes; Pos : Offset)
   with Ghost, Pre => Can_Read (B, Pos) and then Op_Ok (B, Pos);
end Core.Bodies;
