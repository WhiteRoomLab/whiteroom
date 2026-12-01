with Core.Crc;
with Core.Failures;
with Core.Le;

--  The fixed-size formats of the engine (docs 3.5): the header of a segment, the slots of the head, the header of an
--  object file and the header of a checkpoint. A predicate says what the bytes of a format are; a decoder accepts
--  exactly the bytes that the predicate describes, with a version in the window of the program, and says why it
--  refuses the others; an encoder writes the bytes.
package Core.Headers with SPARK_Mode, Pure is
   use Core.Le;
   use type Failures.Failure_Kind;

   --  "whrm-log", "whrm-ckp", "whrm-hed" and "whrm-obj", as little-endian integers.
   Magic_Seg  : constant U64 := 16#676F_6C2D_6D72_6877#;
   Magic_Ckp  : constant U64 := 16#706B_632D_6D72_6877#;
   Magic_Head : constant U64 := 16#6465_682D_6D72_6877#;
   Magic_Obj  : constant U64 := 16#6A62_6F2D_6D72_6877#;

   Seg_Size  : constant := 64;
   Slot_Size : constant := 64;
   Head_Size : constant := 128;
   Obj_Size  : constant := 16;
   Ckp_Size  : constant := 64;

   Max_Int64 : constant U64 := 2**63 - 1;

   --  The CRC-32C of the 60 bytes that hold the words W0 .. W6 and V7, each little-endian. It is a function of the
   --  numbers: two buffers that hold the same words have the same CRC, which the provers cannot tell of two slices.
   function Words_Crc (W0, W1, W2, W3, W4, W5, W6 : U64; V7 : U32) return U32;

   --  The CRC of the 60 bytes at O.
   function Raw_Crc (B : Bytes; O : Offset) return U32
   is (Words_Crc
         (Get64 (B, O),
          Get64 (B, O + 8),
          Get64 (B, O + 16),
          Get64 (B, O + 24),
          Get64 (B, O + 32),
          Get64 (B, O + 40),
          Get64 (B, O + 48),
          Get32 (B, O + 56)))
   with Pre => Fits (B, O, 64);

   function In_Window (P : Params; V : U32) return Boolean
   is (V >= Oldest (P) and then V <= P.Current)
   with Pre => Valid (P);

   --  The program refuses the file whatever follows its version: it starts with the magic and a version, other than
   --  0, that the program does not read.
   function Unreadable (B : Bytes; O : Offset; P : Params; Magic : U64) return Boolean
   is (Fits (B, O, 12)
       and then Get64 (B, O) = Magic
       and then Get32 (B, O + 8) /= 0
       and then not In_Window (P, Get32 (B, O + 8)))
   with Pre => Valid (P);

   ----------------------------------------------------------------------------------------------------------------
   --  Segment header

   type Seg_Header is record
      Version   : U32;
      Gen       : U64;
      Index     : U64;
      First_Seq : U64;
      Salt      : U64;
   end record;

   Null_Seg : constant Seg_Header := (Version => 0, Gen => 0, Index => 0, First_Seq => 0, Salt => 0);

   function Seg_Of (B : Bytes; O : Offset) return Seg_Header
   is (Seg_Header'
         (Version   => Get32 (B, O + 8),
          Gen       => Get64 (B, O + 16),
          Index     => Get64 (B, O + 24),
          First_Seq => Get64 (B, O + 32),
          Salt      => Get64 (B, O + 40)))
   with Pre => Fits (B, O, Seg_Size);

   --  The 64 bytes at O are the header H: the magic, the version, the size, the fields, 12 zero bytes, and the CRC of
   --  the first 60 bytes.
   function Seg_Spec (B : Bytes; O : Offset; H : Seg_Header) return Boolean
   is (Get64 (B, O) = Magic_Seg
       and then Get32 (B, O + 8) = H.Version
       and then Get32 (B, O + 12) = Seg_Size
       and then Get64 (B, O + 16) = H.Gen
       and then Get64 (B, O + 24) = H.Index
       and then Get64 (B, O + 32) = H.First_Seq
       and then Get64 (B, O + 40) = H.Salt
       and then Get64 (B, O + 48) = 0
       and then Get32 (B, O + 56) = 0
       and then Get32 (B, O + 60) = Raw_Crc (B, O))
   with Ghost, Pre => Fits (B, O, Seg_Size);

   function Seg_Accepts (B : Bytes; P : Params; Gen, Index : U64) return Boolean
   is (Fits (B, 0, Seg_Size)
       and then Seg_Spec (B, 0, Seg_Of (B, 0))
       and then In_Window (P, Get32 (B, 8))
       and then Get64 (B, 16) = Gen
       and then Get64 (B, 24) = Index)
   with Ghost, Pre => Valid (P);

   --  parseSegHeader: the header at the start of B, the content of the segment named for the generation Gen and the
   --  index Index. H is zero unless F is Ok.
   procedure Parse_Seg_Header
     (B : Bytes; P : Params; Gen, Index : U64; H : out Seg_Header; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then (F.Kind = Failures.Version) = Unreadable (B, 0, P, Magic_Seg)
       and then (if F.Kind = Failures.Version then F.Args (1) = U64 (Get32 (B, 8)))
       and then (F.Kind = Failures.Ok) = Seg_Accepts (B, P, Gen, Index)
       and then (if F.Kind = Failures.Ok then H = Seg_Of (B, 0));

   --  appendSegHeader: writes H, with its own version, at O.
   procedure Put_Seg_Header (B : in out Bytes; O : Offset; H : Seg_Header)
   with
     Pre  => Fits (B, O, Seg_Size) and then B'Last < Offset'Last,
     Post =>
       Seg_Spec (B, O, H)
       and then (for all J in B'Range => (if J < O or else J >= O + Seg_Size then B (J) = B'Old (J)));

   --  The bytes of a header are determined by its fields.
   procedure Lemma_Seg_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; H : Seg_Header)
   with
     Ghost,
     Pre  =>
       Fits (A, AO, Seg_Size) and then Fits (B, BO, Seg_Size) and then Seg_Spec (A, AO, H) and then Seg_Spec (B, BO, H),
     Post => (for all J in Offset range 0 .. Seg_Size - 1 => A (AO + J) = B (BO + J));

   --  Proof 2: the encoding of a header that the program reads decodes to it.
   procedure Lemma_Seg_Round_Trip (P : Params; H : Seg_Header)
   with Ghost, Pre => Valid (P) and then In_Window (P, H.Version);

   --  Proof 2: a header that decodes encodes again to the same bytes.
   procedure Lemma_Seg_Reencode (B : Bytes; P : Params; Gen, Index : U64)
   with Ghost, Pre => Valid (P) and then B'First = 0 and then B'Last < Offset'Last;

   ----------------------------------------------------------------------------------------------------------------
   --  Slot of the head

   type Head_Slot is record
      Version : U32;
      Counter : U64;
      Gen     : U64;
      Seg     : U64;
      End_Off : U64;
      Seq     : U64;
      Rec_Crc : U32;
   end record;

   Null_Slot : constant Head_Slot :=
     (Version => 0, Counter => 0, Gen => 0, Seg => 0, End_Off => 0, Seq => 0, Rec_Crc => 0);

   function Slot_Of (B : Bytes; O : Offset) return Head_Slot
   is (Head_Slot'
         (Version => Get32 (B, O + 8),
          Counter => Get64 (B, O + 16),
          Gen     => Get64 (B, O + 24),
          Seg     => Get64 (B, O + 32),
          End_Off => Get64 (B, O + 40),
          Seq     => Get64 (B, O + 48),
          Rec_Crc => Get32 (B, O + 56)))
   with Pre => Fits (B, O, Slot_Size);

   function Slot_Spec (B : Bytes; O : Offset; S : Head_Slot) return Boolean
   is (Get64 (B, O) = Magic_Head
       and then Get32 (B, O + 8) = S.Version
       and then Get32 (B, O + 12) = 0
       and then Get64 (B, O + 16) = S.Counter
       and then Get64 (B, O + 24) = S.Gen
       and then Get64 (B, O + 32) = S.Seg
       and then Get64 (B, O + 40) = S.End_Off
       and then Get64 (B, O + 48) = S.Seq
       and then Get32 (B, O + 56) = S.Rec_Crc
       and then Get32 (B, O + 60) = Raw_Crc (B, O))
   with Ghost, Pre => Fits (B, O, Slot_Size);

   --  The slot I (0 or 1) of the head has the counter of its parity, a generation and a segment, and an end that is
   --  at or after the segment header, a multiple of 8, and an int64.
   function Slot_Fields_Ok (S : Head_Slot; I : U64) return Boolean
   is (S.Counter mod 2 = I
       and then S.Gen /= 0
       and then S.Seg /= 0
       and then S.End_Off >= Seg_Size
       and then S.End_Off mod 8 = 0
       and then S.End_Off <= Max_Int64);

   function Slot_Accepts (B : Bytes; O : Offset; P : Params; I : U64) return Boolean
   is (Fits (B, O, Slot_Size)
       and then Slot_Spec (B, O, Slot_Of (B, O))
       and then In_Window (P, Get32 (B, O + 8))
       and then Slot_Fields_Ok (Slot_Of (B, O), I))
   with Ghost, Pre => Valid (P);

   --  parseHeadSlot: the slot I at the start of B. S is zero unless F is Ok.
   procedure Parse_Head_Slot (B : Bytes; P : Params; I : U64; S : out Head_Slot; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then I <= 1 and then B'First = 0 and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then (F.Kind = Failures.Version) = Unreadable (B, 0, P, Magic_Head)
       and then (if F.Kind = Failures.Version then F.Args (1) = U64 (Get32 (B, 8)))
       and then (F.Kind = Failures.Ok) = Slot_Accepts (B, 0, P, I)
       and then (if F.Kind = Failures.Ok then S = Slot_Of (B, 0));

   --  A slot that has the magic of the head is of the version before the program's.
   function Older_Slot (B : Bytes; O : Offset; P : Params) return Boolean
   is (Fits (B, O, 12)
       and then Get64 (B, O) = Magic_Head
       and then Get32 (B, O + 8) /= 0
       and then Get32 (B, O + 8) /= P.Current);

   function Head_Older (B : Bytes; P : Params) return Boolean
   is (Older_Slot (B, 0, P) or else Older_Slot (B, Slot_Size, P));

   function Head_Accepts (B : Bytes; P : Params) return Boolean
   is (B'Length = Head_Size
       and then not Unreadable (B, 0, P, Magic_Head)
       and then not Unreadable (B, Slot_Size, P, Magic_Head)
       and then (Slot_Accepts (B, 0, P, 0) or else Slot_Accepts (B, Slot_Size, P, 1)))
   with Ghost, Pre => Valid (P);

   --  The valid slot with the larger counter; slot 0 if the counters are equal.
   function Head_Choice (B : Bytes; P : Params) return Head_Slot
   is (if Slot_Accepts (B, 0, P, 0)
         and then (not Slot_Accepts (B, Slot_Size, P, 1)
                   or else Slot_Of (B, Slot_Size).Counter <= Slot_Of (B, 0).Counter)
       then Slot_Of (B, 0)
       else Slot_Of (B, Slot_Size))
   with Ghost, Pre => Valid (P) and then Fits (B, 0, Head_Size);

   --  parseHead: the valid slot with the larger counter of the head B, and whether a slot has the version before the
   --  program's. A slot of a version that the program does not read fails the head, whatever the other slot holds;
   --  Older is false then, and S is zero unless F is Ok.
   procedure Parse_Head
     (B : Bytes; P : Params; S : out Head_Slot; Older : out Boolean; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then (F.Kind = Failures.Version)
                = (Unreadable (B, 0, P, Magic_Head) or else Unreadable (B, Slot_Size, P, Magic_Head))
       and then (if Unreadable (B, 0, P, Magic_Head)
                 then F.Args (1) = U64 (Get32 (B, 8))
                 elsif Unreadable (B, Slot_Size, P, Magic_Head)
                 then F.Args (1) = U64 (Get32 (B, Slot_Size + 8)))
       and then Older = (F.Kind /= Failures.Version and then Head_Older (B, P))
       and then (F.Kind = Failures.Ok) = Head_Accepts (B, P)
       and then (if F.Kind = Failures.Ok then S = Head_Choice (B, P));

   --  appendHeadSlot: writes S, with its own version, at O.
   procedure Put_Head_Slot (B : in out Bytes; O : Offset; S : Head_Slot)
   with
     Pre  => Fits (B, O, Slot_Size) and then B'Last < Offset'Last,
     Post =>
       Slot_Spec (B, O, S)
       and then (for all J in B'Range => (if J < O or else J >= O + Slot_Size then B (J) = B'Old (J)));

   procedure Lemma_Slot_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; S : Head_Slot)
   with
     Ghost,
     Pre  =>
       Fits (A, AO, Slot_Size) and then Fits (B, BO, Slot_Size) and then Slot_Spec (A, AO, S)
       and then Slot_Spec (B, BO, S),
     Post => (for all J in Offset range 0 .. Slot_Size - 1 => A (AO + J) = B (BO + J));

   procedure Lemma_Slot_Round_Trip (P : Params; S : Head_Slot)
   with
     Ghost,
     Pre => Valid (P) and then In_Window (P, S.Version) and then Slot_Fields_Ok (S, S.Counter mod 2);

   --  A head of one slot S, and zeros, decodes to S.
   procedure Lemma_Head_Round_Trip (P : Params; S : Head_Slot)
   with
     Ghost,
     Pre => Valid (P) and then In_Window (P, S.Version) and then Slot_Fields_Ok (S, S.Counter mod 2);

   procedure Lemma_Head_Reencode (B : Bytes; P : Params)
   with Ghost, Pre => Valid (P) and then B'First = 0 and then B'Last < Offset'Last;

   ----------------------------------------------------------------------------------------------------------------
   --  Header of an object file

   function Obj_Spec (B : Bytes; O : Offset; V : U32) return Boolean
   is (Get64 (B, O) = Magic_Obj and then Get32 (B, O + 8) = V and then Get32 (B, O + 12) = 0)
   with Ghost, Pre => Fits (B, O, Obj_Size);

   function Obj_Accepts (B : Bytes; P : Params) return Boolean
   is (Fits (B, 0, Obj_Size) and then Obj_Spec (B, 0, Get32 (B, 8)) and then In_Window (P, Get32 (B, 8)))
   with Ghost, Pre => Valid (P);

   --  parseObjHeader: the version of the header at the start of B, the content of an object file. The size is for the
   --  caller to check. V is zero unless F is Ok.
   procedure Parse_Obj_Header (B : Bytes; P : Params; V : out U32; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then (F.Kind = Failures.Version) = Unreadable (B, 0, P, Magic_Obj)
       and then (if F.Kind = Failures.Version then F.Args (1) = U64 (Get32 (B, 8)))
       and then (F.Kind = Failures.Ok) = Obj_Accepts (B, P)
       and then (if F.Kind = Failures.Ok then V = Get32 (B, 8));

   --  appendObjHeader: writes the header of the version V at O.
   procedure Put_Obj_Header (B : in out Bytes; O : Offset; V : U32)
   with
     Pre  => Fits (B, O, Obj_Size) and then B'Last < Offset'Last,
     Post =>
       Obj_Spec (B, O, V)
       and then (for all J in B'Range => (if J < O or else J >= O + Obj_Size then B (J) = B'Old (J)));

   procedure Lemma_Obj_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; V : U32)
   with
     Ghost,
     Pre  =>
       Fits (A, AO, Obj_Size) and then Fits (B, BO, Obj_Size) and then Obj_Spec (A, AO, V) and then Obj_Spec (B, BO, V),
     Post => (for all J in Offset range 0 .. Obj_Size - 1 => A (AO + J) = B (BO + J));

   procedure Lemma_Obj_Round_Trip (P : Params; V : U32)
   with Ghost, Pre => Valid (P) and then In_Window (P, V);

   procedure Lemma_Obj_Reencode (B : Bytes; P : Params)
   with Ghost, Pre => Valid (P) and then B'First = 0 and then B'Last < Offset'Last;

   ----------------------------------------------------------------------------------------------------------------
   --  Header of a checkpoint

   type Ckp_Header is record
      Version  : U32;
      Rec_Crc  : U32;
      Gen      : U64;
      Seq      : U64;
      Seg      : U64;
      Off      : U64;
      Body_Len : U64;
      Body_Crc : U32;
   end record;

   Null_Ckp : constant Ckp_Header :=
     (Version => 0, Rec_Crc => 0, Gen => 0, Seq => 0, Seg => 0, Off => 0, Body_Len => 0, Body_Crc => 0);

   function Ckp_Of (B : Bytes; O : Offset) return Ckp_Header
   is (Ckp_Header'
         (Version  => Get32 (B, O + 8),
          Rec_Crc  => Get32 (B, O + 12),
          Gen      => Get64 (B, O + 16),
          Seq      => Get64 (B, O + 24),
          Seg      => Get64 (B, O + 32),
          Off      => Get64 (B, O + 40),
          Body_Len => Get64 (B, O + 48),
          Body_Crc => Get32 (B, O + 56)))
   with Pre => Fits (B, O, Ckp_Size);

   function Ckp_Spec (B : Bytes; O : Offset; H : Ckp_Header) return Boolean
   is (Get64 (B, O) = Magic_Ckp
       and then Get32 (B, O + 8) = H.Version
       and then Get32 (B, O + 12) = H.Rec_Crc
       and then Get64 (B, O + 16) = H.Gen
       and then Get64 (B, O + 24) = H.Seq
       and then Get64 (B, O + 32) = H.Seg
       and then Get64 (B, O + 40) = H.Off
       and then Get64 (B, O + 48) = H.Body_Len
       and then Get32 (B, O + 56) = H.Body_Crc
       and then Get32 (B, O + 60) = Raw_Crc (B, O))
   with Ghost, Pre => Fits (B, O, Ckp_Size);

   --  The state is after a record: a generation, a sequence number and a segment, the offset of the record in the
   --  segment, which is at or after the segment header, a multiple of 8, and an int64, and a body that fits an int64
   --  with the header.
   function Ckp_Fields_Ok (H : Ckp_Header) return Boolean
   is (H.Gen /= 0
       and then H.Seq /= 0
       and then H.Seg /= 0
       and then H.Off >= Seg_Size
       and then H.Off mod 8 = 0
       and then H.Off <= Max_Int64
       and then H.Body_Len <= Max_Int64 - Ckp_Size);

   function Ckp_Accepts (B : Bytes; P : Params) return Boolean
   is (Fits (B, 0, Ckp_Size)
       and then Ckp_Spec (B, 0, Ckp_Of (B, 0))
       and then In_Window (P, Get32 (B, 8))
       and then Ckp_Fields_Ok (Ckp_Of (B, 0)))
   with Ghost, Pre => Valid (P);

   --  The file is the header, and the body that the header names, with its CRC.
   function Ckp_File_Accepts (B : Bytes; P : Params) return Boolean
   is (Ckp_Accepts (B, P)
       and then U64 (B'Length) = Ckp_Size + Get64 (B, 48)
       and then Crc.Checksum (B (Ckp_Size .. B'Last)) = Get32 (B, 56))
   with Ghost, Pre => Valid (P) and then B'First = 0 and then B'Last < Offset'Last;

   --  parseCkpHeader: the header at the start of B, the content of a checkpoint. H is zero unless F is Ok.
   procedure Parse_Ckp_Header (B : Bytes; P : Params; H : out Ckp_Header; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then (F.Kind = Failures.Version) = Unreadable (B, 0, P, Magic_Ckp)
       and then (if F.Kind = Failures.Version then F.Args (1) = U64 (Get32 (B, 8)))
       and then (F.Kind = Failures.Ok) = Ckp_Accepts (B, P)
       and then (if F.Kind = Failures.Ok then H = Ckp_Of (B, 0));

   --  parseCheckpoint without the body: the header, the size of the file, and the CRC of the body.
   procedure Check_Ckp_File (B : Bytes; P : Params; H : out Ckp_Header; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Offset'Last,
     Post =>
       F.Kind /= Failures.Bad_Call
       and then (F.Kind = Failures.Version) = Unreadable (B, 0, P, Magic_Ckp)
       and then (if F.Kind = Failures.Version then F.Args (1) = U64 (Get32 (B, 8)))
       and then (F.Kind = Failures.Ok) = Ckp_File_Accepts (B, P)
       and then (if F.Kind = Failures.Ok then H = Ckp_Of (B, 0));

   --  appendCkpHeader: writes H, with its own version, at O.
   procedure Put_Ckp_Header (B : in out Bytes; O : Offset; H : Ckp_Header)
   with
     Pre  => Fits (B, O, Ckp_Size) and then B'Last < Offset'Last,
     Post =>
       Ckp_Spec (B, O, H)
       and then (for all J in B'Range => (if J < O or else J >= O + Ckp_Size then B (J) = B'Old (J)));

   procedure Lemma_Ckp_Unique (A : Bytes; AO : Offset; B : Bytes; BO : Offset; H : Ckp_Header)
   with
     Ghost,
     Pre  =>
       Fits (A, AO, Ckp_Size) and then Fits (B, BO, Ckp_Size) and then Ckp_Spec (A, AO, H) and then Ckp_Spec (B, BO, H),
     Post => (for all J in Offset range 0 .. Ckp_Size - 1 => A (AO + J) = B (BO + J));

   procedure Lemma_Ckp_Round_Trip (P : Params; H : Ckp_Header)
   with Ghost, Pre => Valid (P) and then In_Window (P, H.Version) and then Ckp_Fields_Ok (H);

   procedure Lemma_Ckp_Reencode (B : Bytes; P : Params)
   with Ghost, Pre => Valid (P) and then B'First = 0 and then B'Last < Offset'Last;
end Core.Headers;
