with Core.Bodies;
with Core.Failures;
with Core.Le;
with Core.Pieces;
with Core.Ranges;
with Core.Uvs;

--  A whole record body (parseBody): the type and the sequence number, then the ops of a commit, the part and the ops
--  of a base, or the five counts that end a base. The ops are walked by a cursor, which the caller keeps in a record
--  of fixed size: no memory is needed for a body of any number of ops. The predicates, Read_Head and Parse_Body read
--  a body from the first index of its buffer (a slice of a segment); the cursor needs a buffer that starts at 0.
package Core.Records with SPARK_Mode, Pure is
   use Core.Bodies;
   use Core.Le;
   use Core.Pieces;
   use Core.Uvs;
   use type Failures.Failure_Kind;
   use type Failures.Reason;

   Typ_Commit   : constant := 1;
   Typ_Base     : constant := 2;
   Typ_Base_End : constant := 3;

   --  A body that has its type and its sequence number.
   function Has_Start (B : Bytes) return Boolean
   is (B'Length >= Min_Body and then B'Last < Max_Len);

   ----------------------------------------------------------------------------------------------------------------
   --  The type and the sequence number (appendBodyStart): the byte, and 8 bytes of the number.

   procedure Put_Start (B : in out Bytes; Pos : Offset; Typ : Byte; Seq : U64)
   with
     Pre  => B'Last < Max_Len and then Pos >= B'First and then Pos <= B'Last and then B'Last - Pos >= Min_Body - 1,
     Post =>
       B (Pos) = Typ
       and then Get64 (B, Pos + 1) = Seq
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + Min_Body then B (J) = B'Old (J)));

   --  Proof 2: the type and the sequence number that are read are written as the same bytes.
   procedure Lemma_Start_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       Fits (A, AP, Min_Body)
       and then Fits (B, BP, Min_Body)
       and then A'Last < Max_Len
       and then B'Last < Max_Len
       and then A (AP) = B (BP)
       and then Get64 (A, AP + 1) = Get64 (B, BP + 1),
     Post => Ranges.Same (A, AP, B, BP, Min_Body);

   ----------------------------------------------------------------------------------------------------------------
   --  The five counts that end a base: five uvarints.

   type Counts is record
      Parts      : U64;
      Keys       : U64;
      Objects    : U64;
      Events     : U64;
      Next_Event : U64;
   end record;

   Null_Counts : constant Counts := (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0);

   function Be_P2 (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, P))
   with Pre => In_Buf (B, P), Post => Be_P2'Result <= B'Last + 1;

   function Be_P3 (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Be_P2 (B, P)))
   with Pre => In_Buf (B, P), Post => Be_P3'Result <= B'Last + 1;

   function Be_P4 (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Be_P3 (B, P)))
   with Pre => In_Buf (B, P), Post => Be_P4'Result <= B'Last + 1;

   function Be_P5 (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Be_P4 (B, P)))
   with Pre => In_Buf (B, P), Post => Be_P5'Result <= B'Last + 1;

   function Be_Ok (B : Bytes; P : Offset) return Boolean
   is (Uv_Ok (B, P)
       and then Uv_Ok (B, Be_P2 (B, P))
       and then Uv_Ok (B, Be_P3 (B, P))
       and then Uv_Ok (B, Be_P4 (B, P))
       and then Uv_Ok (B, Be_P5 (B, P)))
   with Pre => In_Buf (B, P);

   function Be_Of (B : Bytes; P : Offset) return Counts
   is (Counts'
         (Parts      => Uv_Val (B, P),
          Keys       => Uv_Val (B, Be_P2 (B, P)),
          Objects    => Uv_Val (B, Be_P3 (B, P)),
          Events     => Uv_Val (B, Be_P4 (B, P)),
          Next_Event => Uv_Val (B, Be_P5 (B, P))))
   with Pre => In_Buf (B, P);

   function Be_Next (B : Bytes; P : Offset) return Offset
   is (Uv_Next (B, Be_P5 (B, P)))
   with Pre => In_Buf (B, P), Post => Be_Next'Result <= B'Last + 1;

   function Counts_Size (E : Counts) return Offset
   is (Len_Of (E.Parts) + Len_Of (E.Keys) + Len_Of (E.Objects) + Len_Of (E.Events) + Len_Of (E.Next_Event));

   --  appendBaseEnd without the start.
   procedure Put_Base_End (B : in out Bytes; Pos : Offset; E : Counts; N : out Offset)
   with
     Pre  =>
       B'Last < Max_Len
       and then Pos >= B'First
       and then Pos <= B'Last
       and then B'Last - Pos >= Counts_Size (E) - 1,
     Post =>
       N = Counts_Size (E)
       and then Be_Ok (B, Pos)
       and then Be_Of (B, Pos) = E
       and then Be_Next (B, Pos) = Pos + N
       and then (for all J in B'Range => (if J < Pos or else J >= Pos + N then B (J) = B'Old (J)));

   procedure Lemma_Be_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  =>
       In_Buf (A, AP)
       and then In_Buf (B, BP)
       and then Be_Ok (A, AP)
       and then Be_Ok (B, BP)
       and then Be_Of (A, AP) = Be_Of (B, BP),
     Post =>
       Be_Next (A, AP) - AP = Be_Next (B, BP) - BP
       and then Ranges.Same (A, AP, B, BP, Be_Next (A, AP) - AP);

   --  The counts that are read are written again as the bytes that they were read from.
   procedure Lemma_Be_Reencode (B : Bytes; P : Offset)
   with Ghost, Pre => In_Buf (B, P) and then Be_Ok (B, P);

   ----------------------------------------------------------------------------------------------------------------
   --  The head of a body, and the framing of its ops.

   type Body_Info is record
      Typ       : Byte;       --  1 commit, 2 base, 3 base-end
      Seq       : U64;
      Part      : U64;        --  base
      Ends      : Counts;     --  base-end
      Op_Count  : U64;        --  commit, base
      Ops_First : Offset;     --  where the first op starts; the end of the body for a base-end
   end record;

   Null_Info : constant Body_Info :=
     (Typ       => 0,
      Seq       => 0,
      Part      => 0,
      Ends      => (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0),
      Op_Count  => 0,
      Ops_First => 0);

   --  Everything before the first op of a commit (the count of the ops) or a base (the part, the count), or the
   --  whole of a base-end, whose bytes end with the counts.
   function Head_Ok (B : Bytes) return Boolean
   is (case B (B'First) is
         when Typ_Commit   => Uv_Ok (B, B'First + Min_Body),
         when Typ_Base     => Uv_Ok (B, B'First + Min_Body) and then Uv_Ok (B, Uv_Next (B, B'First + Min_Body)),
         when Typ_Base_End =>
           Be_Ok (B, B'First + Min_Body) and then Be_Next (B, B'First + Min_Body) = B'Last + 1,
         when others       => False)
   with Pre => Has_Start (B);

   function Info_Of (B : Bytes) return Body_Info
   is (case B (B'First) is
         when Typ_Commit   =>
           Body_Info'
             (Typ       => Typ_Commit,
              Seq       => Get64 (B, B'First + 1),
              Part      => 0,
              Ends      => Null_Counts,
              Op_Count  => Uv_Val (B, B'First + Min_Body),
              Ops_First => Uv_Next (B, B'First + Min_Body)),
         when Typ_Base     =>
           Body_Info'
             (Typ       => Typ_Base,
              Seq       => Get64 (B, B'First + 1),
              Part      => Uv_Val (B, B'First + Min_Body),
              Ends      => Null_Counts,
              Op_Count  => Uv_Val (B, Uv_Next (B, B'First + Min_Body)),
              Ops_First => Uv_Next (B, Uv_Next (B, B'First + Min_Body))),
         when Typ_Base_End =>
           Body_Info'
             (Typ       => Typ_Base_End,
              Seq       => Get64 (B, B'First + 1),
              Part      => 0,
              Ends      => Be_Of (B, B'First + Min_Body),
              Op_Count  => 0,
              Ops_First => B'Last + 1),
         when others       => Null_Info)
   with Pre => Has_Start (B);

   --  Where the N ops that start at P end, or Offset'Last if one of them cannot be read: the ops, one after the
   --  other, with nothing between.
   function Walk (B : Bytes; P : Offset; N : U64) return Offset
   is (if N = 0
       then P
       elsif P <= B'Last and then Op_Ok (B, P)
       then Walk (B, Op_Next (B, P), N - 1)
       else Offset'Last)
   with Ghost, Pre => In_Buf (B, P), Subprogram_Variant => (Decreases => N);

   --  The body is one that parseBody reads: the head, and, for a commit or a base, the ops that the count says,
   --  which end where the body ends.
   function Body_Ok (B : Bytes) return Boolean
   is (Has_Start (B)
       and then Head_Ok (B)
       and then (B (B'First) = Typ_Base_End
                 or else Walk (B, Info_Of (B).Ops_First, Info_Of (B).Op_Count) = B'Last + 1))
   with Ghost, Pre => B'Last < Max_Len;

   --  parseBody up to its ops, which a cursor reads: a commit or a base is checked as far as the count of its ops,
   --  and a base-end whole.
   procedure Read_Head (B : Bytes; Info : out Body_Info; F : out Failures.Failure)
   with
     Pre  => B'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = (Has_Start (B) and then Head_Ok (B))
       and then (if F.Kind = Failures.Ok then Info = Info_Of (B) else Info = Null_Info);

   --  parseBody: the whole body, ops and all.
   procedure Parse_Body (B : Bytes; Info : out Body_Info; F : out Failures.Failure)
   with
     Pre  => B'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = Body_Ok (B)
       and then (if F.Kind = Failures.Ok then Info = Info_Of (B) else Info = Null_Info);

   ----------------------------------------------------------------------------------------------------------------
   --  The cursor over the ops of a body: where the next op starts, how many are left, and a check that says that the
   --  cursor was made for a body of this length. The cursor does not trust it: every call reads the op again.

   type Ops_Cursor is record
      Pos   : Offset;
      Left  : U64;
      Len   : Offset;
      Check : U64;
   end record;

   Cursor_Magic : constant U64 := 16#7772_6F70_7363_7572#;

   function Cursor_Check (Len : Offset) return U64
   is (U64 (Len) xor Cursor_Magic);

   Null_Cursor : constant Ops_Cursor := (Pos => 0, Left => 0, Len => 0, Check => 0);

   --  The cursor is one that could be made for B, and has an op to read.
   function Cursor_Ok (B : Bytes; C : Ops_Cursor) return Boolean
   is (B'First = 0
       and then B'Last < Max_Len
       and then C.Len = B'Length
       and then C.Check = Cursor_Check (C.Len)
       and then C.Pos <= B'Last + 1
       and then C.Left > 0);

   --  Reads the head of a commit or of a base and makes the cursor for its ops. A commit or a base without ops is
   --  checked to the end, as a base-end is. Left is the number of ops, which the caller reads one by one.
   procedure Ops_Begin (B : Bytes; C : out Ops_Cursor; Info : out Body_Info; F : out Failures.Failure)
   with
     Pre  => B'First = 0 and then B'Last < Max_Len,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (if F.Kind = Failures.Ok
                 then
                   Has_Start (B)
                   and then Head_Ok (B)
                   and then Info = Info_Of (B)
                   and then C.Len = B'Length
                   and then C.Check = Cursor_Check (C.Len)
                   and then C.Pos = Info.Ops_First
                   and then C.Left = Info.Op_Count
                   and then (if Info.Typ = Typ_Base_End then C.Left = 0)
                   and then (if C.Left = 0 then C.Pos = B'Last + 1)
                 else Info = Null_Info and then C = Null_Cursor)
       and then (if F.Kind = Failures.Ok and then C.Left > 0 then Cursor_Ok (B, C));

   --  The next op, and the cursor after it. The last op is followed by the check that no byte is left.
   procedure Ops_Next (B : Bytes; C : in out Ops_Cursor; O : out Op; F : out Failures.Failure)
   with
     Pre  => Cursor_Ok (B, C),
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then C.Len = C'Old.Len
       and then C.Check = C'Old.Check
       and then (if F.Kind = Failures.Ok
                 then
                   Op_Ok (B, C'Old.Pos)
                   and then O = Op_Of (B, C'Old.Pos)
                   and then C.Pos = Op_Next (B, C'Old.Pos)
                   and then C.Left = C'Old.Left - 1
                   and then (if C.Left = 0 then C.Pos = B'Last + 1)
                   and then Walk (B, C.Pos, C.Left) = Walk (B, C'Old.Pos, C'Old.Left)
                 else O = Null_Op and then C = C'Old);
end Core.Records;
