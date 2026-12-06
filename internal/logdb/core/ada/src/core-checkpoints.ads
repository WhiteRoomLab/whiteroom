with Core.Failures;
with Core.Pieces;
with Core.Ranges;
with Core.Uvs;
with Core.Varint;

--  The body of a checkpoint (checkpoint.go): the numbers of the next event, of the events and of the tables, each table
--  with its keys and values, and the objects, with their places. A cursor walks it, in fixed space: a table, an entry
--  and an object at a time. The cursor checks the order of the tables, of the keys and of the hashes, and the places of
--  the objects, in the order of decodeCheckpoint, fromSorted and ckpObjects.
--
--  The elements have views, writers and lemmas as the ops of Core.Bodies. What is only tested: the comparison of keys
--  and hashes (Go's string order) and the checks of the order and of the place of an object; the cursor's links to the
--  views are in the postconditions.
package Core.Checkpoints with SPARK_Mode, Pure is
   use Core.Pieces;
   use Core.Uvs;
   use type Failures.Failure_Kind;
   use type Failures.Reason;

   Place_Inline : constant := 1;
   Place_File   : constant := 2;

   --  The first offset in a segment where a record can be: the header of 64 bytes and the head of a frame (8).
   First_Off : constant := 72;

   ----------------------------------------------------------------------------------------------------------------
   --  The three numbers that start the body: the next event, the events and the tables.

   type Head is record
      Next_Event : U64;
      Events     : U64;
      Tables     : U64;
   end record;

   function Ch_P2 (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, P))
   with Pre => In_Buf (B, P), Post => Ch_P2'Result <= B'Last + 1;

   function Ch_P3 (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Ch_P2 (B, P)))
   with Pre => In_Buf (B, P), Post => Ch_P3'Result <= B'Last + 1;

   function Ch_Ok (B : Bytes; P : Offset) return Boolean
   is (Uv_Ok (B, P) and then Uv_Ok (B, Ch_P2 (B, P)) and then Uv_Ok (B, Ch_P3 (B, P)))
   with Pre => In_Buf (B, P);

   function Ch_Of (B : Bytes; P : Offset) return Head
   is (Head'
         (Next_Event => Uv_Val (B, P), Events => Uv_Val (B, Ch_P2 (B, P)), Tables => Uv_Val (B, Ch_P3 (B, P))))
   with Pre => In_Buf (B, P);

   function Ch_Next (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Ch_P3 (B, P)))
   with Pre => In_Buf (B, P), Post => Ch_Next'Result <= B'Last + 1;

   function Head_Size (H : Head) return Offset
   is (Varint.Length (H.Next_Event) + Varint.Length (H.Events) + Varint.Length (H.Tables));

   procedure Put_Head (B : in out Bytes; Pos : Offset; H : Head; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Head_Size (H) - 1,
     Post =>
       N = Head_Size (H)
       and then Ch_Ok (B, Pos)
       and then Ch_Of (B, Pos) = H
       and then Ch_Next (B, Pos) = Pos + N
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Lemma_Head_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       In_Buf (A, AP)
       and then In_Buf (B, BP)
       and then Ch_Ok (A, AP)
       and then Ch_Ok (B, BP)
       and then Ch_Of (A, AP) = Ch_Of (B, BP),
     Post =>
       Ch_Next (A, AP) - AP = Ch_Next (B, BP) - BP
       and then Ranges.Same (A, AP, B, BP, Ch_Next (A, AP) - AP);

   ----------------------------------------------------------------------------------------------------------------
   --  The head of a table: its number, which is not 0, and how many keys it has.

   type Table_Head is record
      Id    : U32;
      Count : U64;
   end record;

   function Th_Ok (B : Bytes; P : Offset) return Boolean
   is (Tbl_Ok (B, P) and then Uv_Ok (B, Tbl_Next (B, P)))
   with Pre => In_Buf (B, P);

   function Th_Of (B : Bytes; P : Offset) return Table_Head
   is (Table_Head'(Id => U32 (Uv_Val (B, P) and Max_U32), Count => Uv_Val (B, Tbl_Next (B, P))))
   with Pre => In_Buf (B, P);

   function Th_Next (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Tbl_Next (B, P)))
   with Pre => In_Buf (B, P), Post => Th_Next'Result <= B'Last + 1;

   function Th_Size (T : Table_Head) return Offset
   is (Varint.Length (U64 (T.Id)) + Varint.Length (T.Count));

   procedure Put_Th (B : in out Bytes; Pos : Offset; T : Table_Head; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then T.Id /= 0
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Th_Size (T) - 1,
     Post =>
       N = Th_Size (T)
       and then Th_Ok (B, Pos)
       and then Th_Of (B, Pos) = T
       and then Th_Next (B, Pos) = Pos + N
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Lemma_Th_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       In_Buf (A, AP)
       and then In_Buf (B, BP)
       and then Th_Ok (A, AP)
       and then Th_Ok (B, BP)
       and then Th_Of (A, AP) = Th_Of (B, BP),
     Post =>
       Th_Next (A, AP) - AP = Th_Next (B, BP) - BP
       and then Ranges.Same (A, AP, B, BP, Th_Next (A, AP) - AP);

   ----------------------------------------------------------------------------------------------------------------
   --  An entry of a table: a key and a value.

   type Entry_Head is record
      Key_Len : Offset;
      Val_Len : Offset;
   end record;

   function En_Ok (B : Bytes; P : Offset) return Boolean
   is (Key_Ok (B, P) and then Val_Ok (B, Key_Next (B, P)))
   with Pre => In_Buf (B, P);

   function En_Of (B : Bytes; P : Offset) return Entry_Head
   is (Entry_Head'(Key_Len => Key_Len (B, P), Val_Len => Val_Len (B, Key_Next (B, P))))
   with Pre => In_Buf (B, P);

   function En_Val_Off (B : Bytes; P : Offset) return Offset
   is (Val_Off (B, Key_Next (B, P)))
   with Pre => In_Buf (B, P);

   function En_Next (B : Bytes; P : Offset) return Offset
   is (Val_Next (B, Key_Next (B, P)))
   with Pre => In_Buf (B, P), Post => En_Next'Result <= B'Last + 1;

   function En_Size (E : Entry_Head) return Offset
   is (Varint.Length (U64 (E.Key_Len)) + E.Key_Len + 1 + Varint.Length (U64 (E.Val_Len)) + E.Val_Len)
   with Pre => E.Key_Len <= Max_Key and then E.Val_Len <= Max_Len;

   procedure Put_En
     (B          : in out Bytes;
      Pos        : Offset;
      Key        : Bytes;
      Key_From   : Offset;
      Key_Len    : Offset;
      Value      : Bytes;
      Value_From : Offset;
      Val_Len    : Offset;
      N          : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then Key'Last < Max_Len
       and then Value'Last < Max_Len
       and then Key_Len <= Max_Key
       and then Val_Len <= Max_Len
       and then Key_From >= Key'First
       and then Key_From + Key_Len <= Key'Last + 1
       and then Value_From >= Value'First
       and then Value_From + Val_Len <= Value'Last + 1
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= En_Size (Entry_Head'(Key_Len => Key_Len, Val_Len => Val_Len)) - 1,
     Post =>
       N = En_Size (Entry_Head'(Key_Len => Key_Len, Val_Len => Val_Len))
       and then En_Ok (B, Pos)
       and then En_Of (B, Pos) = Entry_Head'(Key_Len => Key_Len, Val_Len => Val_Len)
       and then En_Next (B, Pos) = Pos + N
       and then (for all K in Offset range 0 .. Key_Len - 1 => B (Key_Off (B, Pos) + K) = Key (Key_From + K))
       and then (for all K in Offset range 0 .. Val_Len - 1 => B (En_Val_Off (B, Pos) + K) = Value (Value_From + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Lemma_En_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       In_Buf (A, AP)
       and then In_Buf (B, BP)
       and then En_Ok (A, AP)
       and then En_Ok (B, BP)
       and then En_Of (A, AP) = En_Of (B, BP)
       and then Ranges.Same (A, Key_Off (A, AP), B, Key_Off (B, BP), En_Of (A, AP).Key_Len)
       and then Ranges.Same (A, En_Val_Off (A, AP), B, En_Val_Off (B, BP), En_Of (A, AP).Val_Len),
     Post =>
       En_Next (A, AP) - AP = En_Next (B, BP) - BP
       and then Ranges.Same (A, AP, B, BP, En_Next (A, AP) - AP);

   ----------------------------------------------------------------------------------------------------------------
   --  An object: its hash, and where it is: in a record (1), by the segment, the offset and the size, or in a file
   --  (2), by the size.

   type Tail is record
      Placement : Byte;
      Seg       : U64;
      Off       : U64;
      Size      : U64;
   end record;

   function Ot_Ok (B : Bytes; P : Offset) return Boolean
   is (P <= B'Last
       and then (case B (P) is
                   when Place_Inline =>
                     Uv_Ok (B, P + 1)
                     and then Uv_Ok (B, Uv_Next (B, P + 1))
                     and then Uv_Ok (B, Uv_Next (B, Uv_Next (B, P + 1))),
                   when Place_File   => Siz_Ok (B, P + 1),
                   when others       => False))
   with Pre => In_Buf (B, P);

   function Ot_Of (B : Bytes; P : Offset) return Tail
   is (case B (P) is
         when Place_Inline =>
           Tail'
             (Placement => Place_Inline,
              Seg       => Uv_Val (B, P + 1),
              Off       => Uv_Val (B, Uv_Next (B, P + 1)),
              Size      => Uv_Val (B, Uv_Next (B, Uv_Next (B, P + 1)))),
         when others       => Tail'(Placement => Place_File, Seg => 0, Off => 0, Size => Uv_Val (B, P + 1)))
   with Pre => In_Buf (B, P) and then P <= B'Last;

   function Ot_Next (B : Bytes; P : Offset) return Offset
   is (case B (P) is
         when Place_Inline => Uv_Next (B, Uv_Next (B, Uv_Next (B, P + 1))),
         when others       => Siz_Next (B, P + 1))
   with Pre => In_Buf (B, P) and then P <= B'Last, Post => Ot_Next'Result <= B'Last + 1;

   --  The tail is one that the writer can make: a place that is known, and 0 for what the place does not use.
   function Tail_Valid (T : Tail) return Boolean
   is (T.Placement = Place_Inline
       or else (T.Placement = Place_File and then T.Seg = 0 and then T.Off = 0 and then T.Size <= Max_I64));

   function Tail_Size (T : Tail) return Offset
   is (if T.Placement = Place_Inline
       then 1 + Varint.Length (T.Seg) + Varint.Length (T.Off) + Varint.Length (T.Size)
       else 1 + Varint.Length (T.Size))
   with Pre => Tail_Valid (T);

   --  The hash and the tail.
   procedure Put_Obj
     (B : in out Bytes; Pos : Offset; Hash : Bytes; Hash_From : Offset; T : Tail; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then Hash'Last < Max_Len
       and then Hash_From >= Hash'First
       and then Hash_From + Hash_Size <= Hash'Last + 1
       and then Tail_Valid (T)
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Hash_Size + Tail_Size (T) - 1,
     Post =>
       N = Hash_Size + Tail_Size (T)
       and then Hash_Ok (B, Pos)
       and then Ot_Ok (B, Pos + Hash_Size)
       and then Ot_Of (B, Pos + Hash_Size) = T
       and then Ot_Next (B, Pos + Hash_Size) = Pos + N
       and then (for all K in Offset range 0 .. Hash_Size - 1 => B (Pos + K) = Hash (Hash_From + K))
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Lemma_Ot_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       In_Buf (A, AP)
       and then In_Buf (B, BP)
       and then AP <= A'Last
       and then BP <= B'Last
       and then Ot_Ok (A, AP)
       and then Ot_Ok (B, BP)
       and then Ot_Of (A, AP) = Ot_Of (B, BP),
     Post =>
       Ot_Next (A, AP) - AP = Ot_Next (B, BP) - BP
       and then Ranges.Same (A, AP, B, BP, Ot_Next (A, AP) - AP);

   --  Proof 2: what is read is written again as the bytes that it was read from.
   procedure Lemma_Head_Reencode (B : Bytes; P : Offset)
   with Ghost, Pre => In_Buf (B, P) and then Ch_Ok (B, P);

   procedure Lemma_Th_Reencode (B : Bytes; P : Offset)
   with Ghost, Pre => In_Buf (B, P) and then Th_Ok (B, P);

   procedure Lemma_En_Reencode (B : Bytes; P : Offset)
   with Ghost, Pre => In_Buf (B, P) and then En_Ok (B, P);

   --  An object: the hash at P and the tail after it.
   procedure Lemma_Obj_Reencode (B : Bytes; P : Offset)
   with Ghost, Pre => In_Buf (B, P) and then Hash_Ok (B, P) and then Ot_Ok (B, P + Hash_Size);

   ----------------------------------------------------------------------------------------------------------------
   --  The order of keys and of hashes: the string order of Go, byte by byte, a prefix before the longer.

   function Lex_Le_From (B : Bytes; AO, AL, BO, BL : Offset; K : Offset) return Boolean
   is (if K >= AL
       then True
       elsif K >= BL
       then False
       elsif B (AO + K) < B (BO + K)
       then True
       elsif B (AO + K) > B (BO + K)
       then False
       else Lex_Le_From (B, AO, AL, BO, BL, K + 1))
   with
     Ghost,
     Pre                 =>
       B'Last < Max_Len
       and then K <= AL
       and then AL <= Max_Len
       and then BL <= Max_Len
       and then AO <= Max_Len
       and then BO <= Max_Len
       and then AO + AL <= B'Last + 1
       and then BO + BL <= B'Last + 1
       and then AO >= B'First
       and then BO >= B'First,
     Subprogram_Variant => (Decreases => AL - K);

   --  Equal bytes from K to K + N - 1 leave the order as it is from K + N on.
   procedure Lemma_Lex_Skip (B : Bytes; AO, AL, BO, BL : Offset; K, N : Offset)
   with
     Ghost,
     Pre  =>
       B'Last < Max_Len
       and then AL <= Max_Len
       and then BL <= Max_Len
       and then AO <= Max_Len
       and then BO <= Max_Len
       and then AO + AL <= B'Last + 1
       and then BO + BL <= B'Last + 1
       and then AO >= B'First
       and then BO >= B'First
       and then N <= Max_Len
       and then K <= AL - N
       and then K <= BL - N
       and then (for all J in Offset range 0 .. N - 1 => B (AO + K + J) = B (BO + K + J)),
     Post => Lex_Le_From (B, AO, AL, BO, BL, K) = Lex_Le_From (B, AO, AL, BO, BL, K + N);

   --  The first stretch is at most the second.
   function Lex_Le (B : Bytes; AO, AL, BO, BL : Offset) return Boolean
   with
     Pre  =>
       B'Last < Max_Len
       and then AL <= Max_Len
       and then BL <= Max_Len
       and then AO <= Max_Len
       and then BO <= Max_Len
       and then AO + AL <= B'Last + 1
       and then BO + BL <= B'Last + 1
       and then AO >= B'First
       and then BO >= B'First,
     Post => Lex_Le'Result = Lex_Le_From (B, AO, AL, BO, BL, 0);

   ----------------------------------------------------------------------------------------------------------------
   --  The cursor: where the next element starts, in what part of the body it is, and what the order checks keep.

   Section_Tables  : constant := 0;
   Section_Entries : constant := 1;
   Section_Objects : constant := 2;
   Section_Done    : constant := 3;

   type Ck_Cursor is record
      Pos           : Offset;
      Section       : U32;
      Tables_Left   : U64;
      Keys_Left     : U64;
      Objects_Left  : U64;
      Prev_Table    : U64;
      Prev_Key_Off  : Offset;
      Prev_Key_Len  : Offset;
      Has_Prev_Key  : U32;
      Viol          : U32;
      Viol_Key_Off  : Offset;
      Viol_Key_Len  : Offset;
      Viol_Prev_Off : Offset;
      Viol_Prev_Len : Offset;
      Prev_Hash_Off : Offset;
      Has_Prev_Hash : U32;
      Next_Event    : U64;
      Events        : U64;
      Len           : Offset;
      Check         : U64;
   end record;

   Null_Cursor : constant Ck_Cursor :=
     (Pos           => 0,
      Section       => 0,
      Tables_Left   => 0,
      Keys_Left     => 0,
      Objects_Left  => 0,
      Prev_Table    => 0,
      Prev_Key_Off  => 0,
      Prev_Key_Len  => 0,
      Has_Prev_Key  => 0,
      Viol          => 0,
      Viol_Key_Off  => 0,
      Viol_Key_Len  => 0,
      Viol_Prev_Off => 0,
      Viol_Prev_Len => 0,
      Prev_Hash_Off => 0,
      Has_Prev_Hash => 0,
      Next_Event    => 0,
      Events        => 0,
      Len           => 0,
      Check         => 0);

   Cursor_Magic : constant U64 := 16#7772_636B_7063_7572#;

   function Cursor_Check (Len : Offset) return U64
   is (U64 (Len) xor Cursor_Magic);

   --  The cursor is one that could be made for B: the places that it keeps are in B.
   function Cursor_Ok (B : Bytes; C : Ck_Cursor) return Boolean
   is (B'First = 0
       and then B'Last < Max_Len
       and then C.Len = B'Length
       and then C.Check = Cursor_Check (C.Len)
       and then C.Pos <= B'Last + 1
       and then C.Section <= Section_Done
       and then (C.Section /= Section_Entries or else C.Keys_Left > 0)
       and then (C.Has_Prev_Key = 0 or else Ranges.Within (B, C.Prev_Key_Off, C.Prev_Key_Len))
       and then (C.Viol = 0
                 or else (Ranges.Within (B, C.Viol_Key_Off, C.Viol_Key_Len)
                          and then Ranges.Within (B, C.Viol_Prev_Off, C.Viol_Prev_Len)))
       and then (C.Has_Prev_Hash = 0 or else Ranges.Within (B, C.Prev_Hash_Off, Hash_Size)));

   --  What the cursor yields: Kind 1 is the head of a table (Id, Count), 2 an entry (the key and the value, by place
   --  and length), 4 the number of the objects (Count), and 3 an object (the hash, and the place: Placement, Seg, Off,
   --  Size). Kind 0 is none, which comes with Done.
   type Ck_Item is record
      Kind      : U32;
      Placement : U32;
      Id        : U64;
      Count     : U64;
      Key_Off   : Offset;
      Key_Len   : Offset;
      Val_Off   : Offset;
      Val_Len   : Offset;
      Hash_Off  : Offset;
      Seg       : U64;
      Off       : U64;
      Size      : U64;
   end record;

   Null_Item : constant Ck_Item :=
     (Kind      => 0,
      Placement => 0,
      Id        => 0,
      Count     => 0,
      Key_Off   => 0,
      Key_Len   => 0,
      Val_Off   => 0,
      Val_Len   => 0,
      Hash_Off  => 0,
      Seg       => 0,
      Off       => 0,
      Size      => 0);

   --  The three numbers that start the body, and the cursor for the rest.
   procedure Ck_Begin (B : Bytes; C : out Ck_Cursor; H : out Head; F : out Failures.Failure)
   with
     Pre  => B'First = 0 and then B'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = (B'Length > 0 and then Ch_Ok (B, 0))
       and then (if F.Kind = Failures.Ok
                 then
                   H = Ch_Of (B, 0)
                   and then Cursor_Ok (B, C)
                   and then C.Pos = Ch_Next (B, 0)
                   and then C.Section = Section_Tables
                   and then C.Tables_Left = H.Tables
                   and then C.Next_Event = H.Next_Event
                   and then C.Events = H.Events
                 else C = Null_Cursor and then H = Head'(Next_Event => 0, Events => 0, Tables => 0));

   --  What Ck_Next says: the cursor after a failure is as it was; after an element, it has moved past it, by the
   --  views that say what the element is, and its counts are those of the framing of the body: a table has its keys
   --  after it, an entry takes one of them, the number of the objects says how many follow, and an object takes one.
   function Ck_Post
     (B : Bytes; Old, C : Ck_Cursor; Item : Ck_Item; Done : Boolean; F : Failures.Failure) return Boolean
   is ((F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then C.Len = Old.Len
       and then C.Check = Old.Check
       and then (if F.Kind /= Failures.Ok then C = Old and then Item = Null_Item and then not Done)
       and then (if F.Kind = Failures.Ok
                 then
                   Cursor_Ok (B, C)
                   and then C.Pos >= Old.Pos
                   and then (Done = (Item.Kind = 0))
                   and then (if Done
                             then
                               C.Pos = Old.Pos
                               and then C.Pos = B'Last + 1
                               and then C.Section = Section_Done
                               and then Old.Objects_Left = 0)
                   and then (if Item.Kind = 1
                             then
                               Th_Ok (B, Old.Pos)
                               and then Th_Of (B, Old.Pos)
                                        = Table_Head'(Id => U32 (Item.Id and Max_U32), Count => Item.Count)
                               and then C.Pos = Th_Next (B, Old.Pos)
                               and then Old.Tables_Left > 0
                               and then C.Tables_Left = Old.Tables_Left - 1
                               and then C.Keys_Left = Item.Count)
                   and then (if Item.Kind = 2
                             then
                               En_Ok (B, Old.Pos)
                               and then En_Of (B, Old.Pos)
                                        = Entry_Head'(Key_Len => Item.Key_Len, Val_Len => Item.Val_Len)
                               and then Item.Key_Off = Key_Off (B, Old.Pos)
                               and then Item.Val_Off = En_Val_Off (B, Old.Pos)
                               and then C.Pos = En_Next (B, Old.Pos)
                               and then Old.Keys_Left > 0
                               and then C.Keys_Left = Old.Keys_Left - 1)
                   and then (if Item.Kind = 4
                             then
                               Uv_Ok (B, Old.Pos)
                               and then Uv_Val (B, Old.Pos) = Item.Count
                               and then C.Pos = Uv_Next (B, Old.Pos)
                               and then Old.Tables_Left = 0
                               and then C.Objects_Left = Item.Count)
                   and then (if Item.Kind = 3
                             then
                               Hash_Ok (B, Old.Pos)
                               and then Ot_Ok (B, Old.Pos + Hash_Size)
                               and then Item.Hash_Off = Old.Pos
                               and then Ot_Of (B, Old.Pos + Hash_Size)
                                        = Tail'
                                            (Placement => Byte (Item.Placement and 255),
                                             Seg       => Item.Seg,
                                             Off       => Item.Off,
                                             Size      => Item.Size)
                               and then C.Pos = Ot_Next (B, Old.Pos + Hash_Size)
                               and then Old.Objects_Left > 0
                               and then C.Objects_Left = Old.Objects_Left - 1)))
   with Ghost, Pre => Cursor_Ok (B, Old);

   --  The next element, or Done: after the last, the check that no byte is left, and that the counts of the events
   --  are as decodeCheckpoint wants them. Seg_Max is the segment of the header of the checkpoint (its limit for the
   --  place of an object); P has the bound of an object in a record. After a failure the cursor is as it was.
   procedure Ck_Next
     (B       : Bytes;
      Seg_Max : U64;
      P       : Params;
      C       : in out Ck_Cursor;
      Item    : out Ck_Item;
      Done    : out Boolean;
      F       : out Failures.Failure)
   with
     Pre  => Valid (P) and then Cursor_Ok (B, C) and then C.Section < Section_Done,
     Post => Ck_Post (B, C'Old, C, Item, Done, F);
end Core.Checkpoints;
