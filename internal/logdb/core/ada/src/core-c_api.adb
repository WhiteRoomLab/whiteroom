with Ada.Unchecked_Conversion;
with Core.Bodies;
with Core.C_API.Decide;
with Core.C_Compact;
with Core.C_Salvage;
with Core.C_Write;
with Core.Checkpoints;
with Core.Crc;
with Core.Failures;
with Core.Frames;
with Core.Headers;
with Core.Le;
with Core.Pieces;
with Core.Records;
with Core.Varint;

package body Core.C_API with SPARK_Mode => Off is
   use type C.size_t;
   use type System.Address;
   use type Failures.Failure_Kind;

   --  Go lengths fit, but the core refuses what the proof does not cover.
   Max_N : constant := Offset'Last - 1;

   Empty : constant Bytes (0 .. -1) := [others => 0];

   Zero_Failure : constant C_Failure :=
     (Kind => 0, Code => 0, Args => [others => 0], Span_Off => [others => 0], Span_Len => [others => 0],
      File_Offset => 0);

   Zero_Seg : constant C_Seg_Header := (Gen => 0, Index => 0, First_Seq => 0, Salt => 0, Version => 0, Reserved => 0);

   Zero_Slot : constant C_Head_Slot :=
     (Counter => 0, Gen => 0, Seg => 0, End_Off => 0, Seq => 0, Version => 0, Rec_Crc => 0);

   Zero_Ckp : constant C_Ckp_Header :=
     (Gen => 0, Seq => 0, Seg => 0, Off => 0, Body_Len => 0, Version => 0, Rec_Crc => 0, Body_Crc => 0, Reserved => 0);

   function Read_Params (A : System.Address; P : out Params) return Boolean;

   function Guard (B : System.Address; N : C.size_t; Par : System.Address; P : out Params) return Boolean;

   procedure Store_Failure (F : System.Address; X : Failures.Failure);

   function Kind_Of (X : Failures.Failure) return C.int;

   procedure Store_Seg (H : System.Address; X : Headers.Seg_Header);

   procedure Store_Slot (S : System.Address; X : Headers.Head_Slot);

   procedure Store_Ckp (H : System.Address; X : Headers.Ckp_Header);

   function Big_Ok (B : System.Address; N : C.size_t) return Boolean;

   function Guard_Big (B : System.Address; N : C.size_t; Par : System.Address; P : out Params) return Boolean;

   function Overlap (A : System.Address; AL : C.size_t; B : System.Address; BL : C.size_t) return Boolean;

   procedure Store_Info (I : System.Address; X : Records.Body_Info);

   procedure Clear_Failure (F : System.Address);

   procedure Clear_Info (I : System.Address);

   function Op_To_C (O : Bodies.Op; Pos : Offset) return C_Op;

   function Within_N (Off, Len : Unsigned_64; N : C.size_t) return Boolean;

   function Within_Flag (Flag : Unsigned_32; Off, Len : Unsigned_64; N : C.size_t) return Boolean;

   function Cursor_Valid (In_C : C_Ckp_Cursor; N : C.size_t) return Boolean;

   function Ckp_Of_C (In_C : C_Ckp_Cursor) return Checkpoints.Ck_Cursor;

   function Ckp_To_C (X : Checkpoints.Ck_Cursor) return C_Ckp_Cursor;

   function Op_Of_C (In_O : C_Op; Klen, Vlen : C.size_t; O : out Bodies.Op) return Boolean;

   function Crc32c_Of
     (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address; Soft : Boolean) return C.int;

   --  Reads the parameters at A; False if there are none or they are not valid.
   function Read_Params (A : System.Address; P : out Params) return Boolean is
   begin
      P := (Current => 1, Max_Body => 9);
      if A = System.Null_Address then
         return False;
      end if;
      declare
         In_P : constant C_Params with Import, Address => A;
      begin
         P := (Current => U32 (In_P.Current), Max_Body => U32 (In_P.Max_Body));
      end;
      return Valid (P);
   end Read_Params;

   --  The checks that every decoder makes of its buffer and parameters.
   function Guard (B : System.Address; N : C.size_t; Par : System.Address; P : out Params) return Boolean is
   begin
      if N > Max_N or else (N > 0 and then B = System.Null_Address) then
         P := (Current => 1, Max_Body => 9);
         return False;
      end if;
      return Read_Params (Par, P);
   end Guard;

   procedure Store_Failure (F : System.Address; X : Failures.Failure) is
      Out_F : C_Failure with Import, Address => F;
   begin
      Out_F :=
        (Kind        => Unsigned_32 (Failures.Failure_Kind'Pos (X.Kind)),
         Code        => Unsigned_32 (Failures.Reason'Pos (X.Code)),
         Args        => [Unsigned_64 (X.Args (1)), Unsigned_64 (X.Args (2)), Unsigned_64 (X.Args (3)),
                         Unsigned_64 (X.Args (4))],
         Span_Off    => [Unsigned_64 (X.Span_Off (1)), Unsigned_64 (X.Span_Off (2))],
         Span_Len    => [Unsigned_64 (X.Span_Len (1)), Unsigned_64 (X.Span_Len (2))],
         File_Offset => Integer_64 (X.File_Offset));
   end Store_Failure;

   function Kind_Of (X : Failures.Failure) return C.int is
   begin
      return C.int (Failures.Failure_Kind'Pos (X.Kind));
   end Kind_Of;

   procedure Store_Seg (H : System.Address; X : Headers.Seg_Header) is
      Out_H : C_Seg_Header with Import, Address => H;
   begin
      Out_H :=
        (Gen       => Unsigned_64 (X.Gen),
         Index     => Unsigned_64 (X.Index),
         First_Seq => Unsigned_64 (X.First_Seq),
         Salt      => Unsigned_64 (X.Salt),
         Version   => Unsigned_32 (X.Version),
         Reserved  => 0);
   end Store_Seg;

   procedure Store_Slot (S : System.Address; X : Headers.Head_Slot) is
      Out_S : C_Head_Slot with Import, Address => S;
   begin
      Out_S :=
        (Counter => Unsigned_64 (X.Counter),
         Gen     => Unsigned_64 (X.Gen),
         Seg     => Unsigned_64 (X.Seg),
         End_Off => Unsigned_64 (X.End_Off),
         Seq     => Unsigned_64 (X.Seq),
         Version => Unsigned_32 (X.Version),
         Rec_Crc => Unsigned_32 (X.Rec_Crc));
   end Store_Slot;

   procedure Store_Ckp (H : System.Address; X : Headers.Ckp_Header) is
      Out_H : C_Ckp_Header with Import, Address => H;
   begin
      Out_H :=
        (Gen      => Unsigned_64 (X.Gen),
         Seq      => Unsigned_64 (X.Seq),
         Seg      => Unsigned_64 (X.Seg),
         Off      => Unsigned_64 (X.Off),
         Body_Len => Unsigned_64 (X.Body_Len),
         Version  => Unsigned_32 (X.Version),
         Rec_Crc  => Unsigned_32 (X.Rec_Crc),
         Body_Crc => Unsigned_32 (X.Body_Crc),
         Reserved => 0);
   end Store_Ckp;


   function To_Num is new Ada.Unchecked_Conversion (System.Address, Unsigned_64);

   --  The buffers of the variable-length formats are looked at up to Max_Len bytes, which the proof covers.
   function Big_Ok (B : System.Address; N : C.size_t) return Boolean
   is (N <= Max_Len and then (N = 0 or else B /= System.Null_Address));

   function Guard_Big (B : System.Address; N : C.size_t; Par : System.Address; P : out Params) return Boolean is
   begin
      if not Big_Ok (B, N) then
         P := (Current => 1, Max_Body => 9);
         return False;
      end if;
      return Read_Params (Par, P);
   end Guard_Big;

   --  The two stretches share a byte. Both are well inside the address space, so nothing wraps.
   function Overlap (A : System.Address; AL : C.size_t; B : System.Address; BL : C.size_t) return Boolean
   is (AL > 0
       and then BL > 0
       and then To_Num (A) < To_Num (B) + Unsigned_64 (BL)
       and then To_Num (B) < To_Num (A) + Unsigned_64 (AL));

   procedure Store_Info (I : System.Address; X : Records.Body_Info) is
      Out_I : C_Body_Info with Import, Address => I;
   begin
      Out_I :=
        (Seq       => Unsigned_64 (X.Seq),
         Part      => Unsigned_64 (X.Part),
         Counts    =>
           (Parts      => Unsigned_64 (X.Ends.Parts),
            Keys       => Unsigned_64 (X.Ends.Keys),
            Objects    => Unsigned_64 (X.Ends.Objects),
            Events     => Unsigned_64 (X.Ends.Events),
            Next_Event => Unsigned_64 (X.Ends.Next_Event)),
         Op_Count  => Unsigned_64 (X.Op_Count),
         Ops_First => Unsigned_64 (X.Ops_First),
         Typ       => Unsigned_32 (X.Typ),
         Reserved  => 0);
   end Store_Info;

   --  The op of a descriptor, which the caller of an encoder fills: the code, and what the code uses; the lengths are
   --  those of the key and the value that are given. False if the encoder cannot write it.
   function Op_Of_C (In_O : C_Op; Klen, Vlen : C.size_t; O : out Bodies.Op) return Boolean is
      Code : constant Unsigned_32 := In_O.Code;
   begin
      O := Bodies.Null_Op;
      if Code < 1 or else Code > 5 or else Klen > Max_Len or else Vlen > Max_Len then
         return False;
      end if;
      case Code is
         when 1 | 2 =>
            if In_O.Table > Unsigned_64 (U32'Last) then
               return False;
            end if;
            O.Table := U32 (In_O.Table);
            O.Key_Len := Offset (Klen);
            if Code = 1 then
               O.Value_Len := Offset (Vlen);
            end if;

         when 3 =>
            O.Value_Len := Offset (Vlen);

         when 4 =>
            O.Size := U64 (In_O.Size);

         when others =>
            O.Number := U64 (In_O.Number);
            O.Seq := U64 (In_O.Seq);
            O.Value_Len := Offset (Vlen);
      end case;
      O.Code := Byte (Code);
      return Bodies.Op_Valid (O);
   end Op_Of_C;

   function Crc32c_Of
     (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address; Soft : Boolean) return C.int
   is
   begin
      if Result = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_V : U32 with Import, Address => Result;
      begin
         Out_V := 0;
         if N > Max_N or else (N > 0 and then P = System.Null_Address) then
            return Status_Bad_Call;
         end if;
         if N = 0 then
            Out_V := U32 (Init);
            return Status_OK;
         end if;
         declare
            B : constant Bytes (0 .. Offset (N) - 1) with Import, Address => P;
         begin
            Out_V := (if Soft then Crc.Update_Soft (U32 (Init), B) else Crc.Update (U32 (Init), B));
            return Status_OK;
         end;
      end;
   end Crc32c_Of;

   function Crc32c (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int
   is (Crc32c_Of (P, N, Init, Result, Soft => False));

   function Crc32c_Soft (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int
   is (Crc32c_Of (P, N, Init, Result, Soft => True));

   function Oldest (P : System.Address; Result : System.Address) return C.int is
   begin
      if Result = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_V : U32 with Import, Address => Result;
         V     : Params;
      begin
         Out_V := 0;
         if not Read_Params (P, V) then
            return Status_Bad_Call;
         end if;
         Out_V := Core.Oldest (V);
         return Status_OK;
      end;
   end Oldest;

   function Uvarint_Get
     (B : System.Address; N : C.size_t; From : C.size_t; V : System.Address; Len : System.Address) return C.int
   is
      R : Varint.Decoded;
   begin
      if V = System.Null_Address or else Len = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_V : Unsigned_64 with Import, Address => V;
         Out_L : C.size_t with Import, Address => Len;
      begin
         Out_V := 0;
         Out_L := 0;
         if N > Max_N or else (N > 0 and then B = System.Null_Address) or else From > N then
            return Status_Bad_Call;
         end if;
         if N = 0 then
            R := Varint.Decode (Empty, 0);
         else
            declare
               Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
            begin
               R := Varint.Decode (Buf, Offset (From));
            end;
         end if;
         case R.R is
            when Varint.Ok =>
               Out_V := Unsigned_64 (R.V);
               Out_L := C.size_t (R.N);
               return Status_OK;

            when Varint.Short =>
               return Status_Short;

            when Varint.Bad =>
               Out_L := C.size_t (R.N);
               return Status_Bad;
         end case;
      end;
   end Uvarint_Get;

   function Uvarint_Put (Result : System.Address; V : Unsigned_64; Len : System.Address) return C.int is
   begin
      if Result = System.Null_Address or else Len = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_B : Bytes (0 .. 9) with Import, Address => Result;
         Out_L : C.size_t with Import, Address => Len;
         N     : Varint.Count;
      begin
         Varint.Put (Out_B, 0, U64 (V), N);
         Out_L := C.size_t (N);
         return Status_OK;
      end;
   end Uvarint_Put;

   function Seg_Header_Parse
     (B     : System.Address;
      N     : C.size_t;
      P     : System.Address;
      Gen   : Unsigned_64;
      Index : Unsigned_64;
      H     : System.Address;
      F     : System.Address)
      return C.int
   is
      Pr  : Params;
      Res : Headers.Seg_Header := Headers.Null_Seg;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if H = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_H : C_Seg_Header with Import, Address => H;
         Out_F : C_Failure with Import, Address => F;
      begin
         Out_H := Zero_Seg;
         Out_F := Zero_Failure;
      end;
      if not Guard (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Headers.Parse_Seg_Header (Empty, Pr, U64 (Gen), U64 (Index), Res, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Headers.Parse_Seg_Header (Buf, Pr, U64 (Gen), U64 (Index), Res, Fl);
         end;
      end if;
      Store_Seg (H, Res);
      Store_Failure (F, Fl);
      return Kind_Of (Fl);
   end Seg_Header_Parse;

   function Seg_Header_Put (Result : System.Address; P : System.Address; H : System.Address) return C.int is
      Pr : Params;
   begin
      if Result = System.Null_Address or else H = System.Null_Address or else not Read_Params (P, Pr) then
         return Status_Bad_Call;
      end if;
      declare
         In_H  : constant C_Seg_Header with Import, Address => H;
         Out_B : Bytes (0 .. Headers.Seg_Size - 1) with Import, Address => Result;
      begin
         Headers.Put_Seg_Header
           (Out_B,
            0,
            (Version   => Pr.Current,
             Gen       => U64 (In_H.Gen),
             Index     => U64 (In_H.Index),
             First_Seq => U64 (In_H.First_Seq),
             Salt      => U64 (In_H.Salt)));
         return Status_OK;
      end;
   end Seg_Header_Put;

   function Head_Slot_Parse
     (B : System.Address; N : C.size_t; P : System.Address; I : Unsigned_32; S : System.Address; F : System.Address)
      return C.int
   is
      Pr  : Params;
      Res : Headers.Head_Slot := Headers.Null_Slot;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if S = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_S : C_Head_Slot with Import, Address => S;
         Out_F : C_Failure with Import, Address => F;
      begin
         Out_S := Zero_Slot;
         Out_F := Zero_Failure;
      end;
      if I > 1 or else not Guard (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Headers.Parse_Head_Slot (Empty, Pr, U64 (I), Res, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Headers.Parse_Head_Slot (Buf, Pr, U64 (I), Res, Fl);
         end;
      end if;
      Store_Slot (S, Res);
      Store_Failure (F, Fl);
      return Kind_Of (Fl);
   end Head_Slot_Parse;

   function Head_Parse
     (B     : System.Address;
      N     : C.size_t;
      P     : System.Address;
      S     : System.Address;
      Older : System.Address;
      F     : System.Address)
      return C.int
   is
      Pr  : Params;
      Res : Headers.Head_Slot := Headers.Null_Slot;
      Old : Boolean := False;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if S = System.Null_Address or else Older = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_S : C_Head_Slot with Import, Address => S;
         Out_O : Unsigned_32 with Import, Address => Older;
         Out_F : C_Failure with Import, Address => F;
      begin
         Out_S := Zero_Slot;
         Out_O := 0;
         Out_F := Zero_Failure;
      end;
      if not Guard (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Headers.Parse_Head (Empty, Pr, Res, Old, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Headers.Parse_Head (Buf, Pr, Res, Old, Fl);
         end;
      end if;
      declare
         Out_O : Unsigned_32 with Import, Address => Older;
      begin
         Out_O := (if Old then 1 else 0);
      end;
      Store_Slot (S, Res);
      Store_Failure (F, Fl);
      return Kind_Of (Fl);
   end Head_Parse;

   function Head_Slot_Put (Result : System.Address; P : System.Address; S : System.Address) return C.int is
      Pr : Params;
   begin
      if Result = System.Null_Address or else S = System.Null_Address or else not Read_Params (P, Pr) then
         return Status_Bad_Call;
      end if;
      declare
         In_S  : constant C_Head_Slot with Import, Address => S;
         Out_B : Bytes (0 .. Headers.Slot_Size - 1) with Import, Address => Result;
      begin
         Headers.Put_Head_Slot
           (Out_B,
            0,
            (Version => Pr.Current,
             Counter => U64 (In_S.Counter),
             Gen     => U64 (In_S.Gen),
             Seg     => U64 (In_S.Seg),
             End_Off => U64 (In_S.End_Off),
             Seq     => U64 (In_S.Seq),
             Rec_Crc => U32 (In_S.Rec_Crc)));
         return Status_OK;
      end;
   end Head_Slot_Put;

   function Obj_Header_Parse
     (B : System.Address; N : C.size_t; P : System.Address; V : System.Address; F : System.Address) return C.int
   is
      Pr  : Params;
      Res : U32 := 0;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if V = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_V : Unsigned_32 with Import, Address => V;
         Out_F : C_Failure with Import, Address => F;
      begin
         Out_V := 0;
         Out_F := Zero_Failure;
      end;
      if not Guard (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Headers.Parse_Obj_Header (Empty, Pr, Res, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Headers.Parse_Obj_Header (Buf, Pr, Res, Fl);
         end;
      end if;
      declare
         Out_V : Unsigned_32 with Import, Address => V;
      begin
         Out_V := Unsigned_32 (Res);
      end;
      Store_Failure (F, Fl);
      return Kind_Of (Fl);
   end Obj_Header_Parse;

   function Obj_Header_Put (Result : System.Address; P : System.Address) return C.int is
      Pr : Params;
   begin
      if Result = System.Null_Address or else not Read_Params (P, Pr) then
         return Status_Bad_Call;
      end if;
      declare
         Out_B : Bytes (0 .. Headers.Obj_Size - 1) with Import, Address => Result;
      begin
         Headers.Put_Obj_Header (Out_B, 0, Pr.Current);
         return Status_OK;
      end;
   end Obj_Header_Put;

   function Ckp_Header_Parse
     (B : System.Address; N : C.size_t; P : System.Address; H : System.Address; F : System.Address) return C.int
   is
      Pr  : Params;
      Res : Headers.Ckp_Header := Headers.Null_Ckp;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if H = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_H : C_Ckp_Header with Import, Address => H;
         Out_F : C_Failure with Import, Address => F;
      begin
         Out_H := Zero_Ckp;
         Out_F := Zero_Failure;
      end;
      if not Guard (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Headers.Parse_Ckp_Header (Empty, Pr, Res, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Headers.Parse_Ckp_Header (Buf, Pr, Res, Fl);
         end;
      end if;
      Store_Ckp (H, Res);
      Store_Failure (F, Fl);
      return Kind_Of (Fl);
   end Ckp_Header_Parse;

   function Ckp_Parse
     (B : System.Address; N : C.size_t; P : System.Address; H : System.Address; F : System.Address) return C.int
   is
      Pr  : Params;
      Res : Headers.Ckp_Header := Headers.Null_Ckp;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if H = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_H : C_Ckp_Header with Import, Address => H;
         Out_F : C_Failure with Import, Address => F;
      begin
         Out_H := Zero_Ckp;
         Out_F := Zero_Failure;
      end;
      if not Guard (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Headers.Check_Ckp_File (Empty, Pr, Res, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Headers.Check_Ckp_File (Buf, Pr, Res, Fl);
         end;
      end if;
      Store_Ckp (H, Res);
      Store_Failure (F, Fl);
      return Kind_Of (Fl);
   end Ckp_Parse;

   function Ckp_Header_Put (Result : System.Address; P : System.Address; H : System.Address) return C.int is
      Pr : Params;
   begin
      if Result = System.Null_Address or else H = System.Null_Address or else not Read_Params (P, Pr) then
         return Status_Bad_Call;
      end if;
      declare
         In_H  : constant C_Ckp_Header with Import, Address => H;
         Out_B : Bytes (0 .. Headers.Ckp_Size - 1) with Import, Address => Result;
      begin
         Headers.Put_Ckp_Header
           (Out_B,
            0,
            (Version  => Pr.Current,
             Rec_Crc  => U32 (In_H.Rec_Crc),
             Gen      => U64 (In_H.Gen),
             Seq      => U64 (In_H.Seq),
             Seg      => U64 (In_H.Seg),
             Off      => U64 (In_H.Off),
             Body_Len => U64 (In_H.Body_Len),
             Body_Crc => U32 (In_H.Body_Crc)));
         return Status_OK;
      end;
   end Ckp_Header_Put;


   procedure Clear_Failure (F : System.Address) is
      Out_F : C_Failure with Import, Address => F;
   begin
      Out_F := Zero_Failure;
   end Clear_Failure;

   procedure Clear_Info (I : System.Address) is
   begin
      Store_Info (I, Records.Null_Info);
   end Clear_Info;

   function Frame_Parse
     (B         : System.Address;
      N         : C.size_t;
      Salt      : Unsigned_64;
      P         : System.Address;
      Body_Len  : System.Address;
      Frame_Len : System.Address;
      Crc       : System.Address;
      F         : System.Address)
      return C.int
   is
      Pr : Params;
      Bl : U32 := 0;
      Fl : Offset := 0;
      Cr : U32 := 0;
      Fa : Failures.Failure := Failures.No_Failure;
   begin
      if Body_Len = System.Null_Address
        or else Frame_Len = System.Null_Address
        or else Crc = System.Null_Address
        or else F = System.Null_Address
      then
         return Status_Bad_Call;
      end if;
      declare
         Out_B : Unsigned_32 with Import, Address => Body_Len;
         Out_L : C.size_t with Import, Address => Frame_Len;
         Out_C : Unsigned_32 with Import, Address => Crc;
      begin
         Out_B := 0;
         Out_L := 0;
         Out_C := 0;
      end;
      Clear_Failure (F);
      if not Guard_Big (B, N, P, Pr) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Frames.Parse_Frame (Empty, 0, U64 (Salt), Pr, Bl, Fl, Fa);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Frames.Parse_Frame (Buf, 0, U64 (Salt), Pr, Bl, Fl, Fa);
            if Fa.Kind = Failures.Ok then
               Cr := Le.Get32 (Buf, 4);
            end if;
         end;
      end if;
      declare
         Out_B : Unsigned_32 with Import, Address => Body_Len;
         Out_L : C.size_t with Import, Address => Frame_Len;
         Out_C : Unsigned_32 with Import, Address => Crc;
      begin
         Out_B := Unsigned_32 (Bl);
         Out_L := C.size_t (Fl);
         Out_C := Unsigned_32 (Cr);
      end;
      Store_Failure (F, Fa);
      return Kind_Of (Fa);
   end Frame_Parse;

   function Frame_Put
     (Result  : System.Address;
      Cap     : C.size_t;
      Salt    : Unsigned_64;
      Payload : System.Address;
      Len     : C.size_t;
      P       : System.Address;
      Written : System.Address)
      return C.int
   is
      Pr : Params;
      Nw : Offset;
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address
        or else Payload = System.Null_Address
        or else not Read_Params (P, Pr)
        or else Len < Frames.Min_Body
        or else Len > C.size_t (Pr.Max_Body)
      then
         return Status_Bad_Call;
      end if;
      declare
         Need : constant Offset := Frames.Frame_Len (Offset (Len));
      begin
         if Cap < C.size_t (Need) or else Overlap (Result, C.size_t (Need), Payload, Len) then
            return Status_Bad_Call;
         end if;
         declare
            Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
            Pay   : constant Bytes (0 .. Offset (Len) - 1) with Import, Address => Payload;
            Out_W : C.size_t with Import, Address => Written;
         begin
            Frames.Put_Frame (Out_B, U64 (Salt), Pay, Nw);
            Out_W := C.size_t (Nw);
            return Status_OK;
         end;
      end;
   end Frame_Put;

   function Body_Parse (B : System.Address; N : C.size_t; Info : System.Address; F : System.Address) return C.int is
      Inf : Records.Body_Info := Records.Null_Info;
      Fa  : Failures.Failure := Failures.No_Failure;
   begin
      if Info = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Info (Info);
      Clear_Failure (F);
      if not Big_Ok (B, N) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Records.Parse_Body (Empty, Inf, Fa);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Records.Parse_Body (Buf, Inf, Fa);
         end;
      end if;
      Store_Info (Info, Inf);
      Store_Failure (F, Fa);
      return Kind_Of (Fa);
   end Body_Parse;

   function Ops_Begin
     (B : System.Address; N : C.size_t; Cursor : System.Address; Info : System.Address; F : System.Address)
      return C.int
   is
      Cur : Records.Ops_Cursor := Records.Null_Cursor;
      Inf : Records.Body_Info := Records.Null_Info;
      Fa  : Failures.Failure := Failures.No_Failure;
   begin
      if Cursor = System.Null_Address or else Info = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_C : C_Ops_Cursor with Import, Address => Cursor;
      begin
         Out_C := (Pos => 0, Left => 0, Len => 0, Check => 0);
      end;
      Clear_Info (Info);
      Clear_Failure (F);
      if not Big_Ok (B, N) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Records.Ops_Begin (Empty, Cur, Inf, Fa);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Records.Ops_Begin (Buf, Cur, Inf, Fa);
         end;
      end if;
      declare
         Out_C : C_Ops_Cursor with Import, Address => Cursor;
      begin
         Out_C :=
           (Pos   => Unsigned_64 (Cur.Pos),
            Left  => Unsigned_64 (Cur.Left),
            Len   => Unsigned_64 (Cur.Len),
            Check => Unsigned_64 (Cur.Check));
      end;
      Store_Info (Info, Inf);
      Store_Failure (F, Fa);
      return Kind_Of (Fa);
   end Ops_Begin;

   --  Cap is limited so that the array of descriptors is a size that a caller can have.
   Max_Batch : constant := 2**20;

   type C_Op_Array is array (C.size_t range <>) of C_Op with Convention => C;

   --  The descriptor of an op that was read at Pos in the body: the places of its key, its value and its hash.
   function Op_To_C (O : Bodies.Op; Pos : Offset) return C_Op is
      Code : constant Byte := O.Code;
   begin
      return
        (Table     => Unsigned_64 (O.Table),
         Key_Off   => (if Code = 1 or else Code = 2 then Unsigned_64 (Pos + Bodies.Key_Rel (O)) else 0),
         Key_Len   => Unsigned_64 (O.Key_Len),
         Value_Off =>
           (if Code = 1 or else Code = 3 or else Code = 5 then Unsigned_64 (Pos + Bodies.Value_Rel (O)) else 0),
         Value_Len => Unsigned_64 (O.Value_Len),
         Hash_Off  => (if Code = 3 or else Code = 4 then Unsigned_64 (Pos + 1) else 0),
         Size      => Unsigned_64 (O.Size),
         Number    => Unsigned_64 (O.Number),
         Seq       => Unsigned_64 (O.Seq),
         Code      => Unsigned_32 (Code),
         Reserved  => 0);
   end Op_To_C;

   --  Reads the ops of Buf that fit in Cap descriptors, or up to the first failure.
   procedure Next_Batch
     (Buf   : Bytes;
      Cur   : in out Records.Ops_Cursor;
      Ops   : System.Address;
      Cap   : C.size_t;
      Count : out C.size_t;
      Fa    : out Failures.Failure);

   procedure Next_Batch
     (Buf   : Bytes;
      Cur   : in out Records.Ops_Cursor;
      Ops   : System.Address;
      Cap   : C.size_t;
      Count : out C.size_t;
      Fa    : out Failures.Failure)
   is
      O : Bodies.Op;
   begin
      Count := 0;
      Fa := Failures.No_Failure;
      if Cap = 0 then
         return;
      end if;
      declare
         Out_Ops : C_Op_Array (0 .. Cap - 1) with Import, Address => Ops;
      begin
         while Count < Cap and then Cur.Left > 0 loop
            declare
               Pos0 : constant Offset := Cur.Pos;
            begin
               Records.Ops_Next (Buf, Cur, O, Fa);
               exit when Fa.Kind /= Failures.Ok;
               Out_Ops (Count) := Op_To_C (O, Pos0);
               Count := Count + 1;
            end;
         end loop;
      end;
   end Next_Batch;

   function Ops_Next
     (B      : System.Address;
      N      : C.size_t;
      Cursor : System.Address;
      Ops    : System.Address;
      Cap    : C.size_t;
      Got    : System.Address;
      F      : System.Address)
      return C.int
   is
      Cur   : Records.Ops_Cursor;
      Fa    : Failures.Failure := Failures.No_Failure;
      Count : C.size_t := 0;
   begin
      if Cursor = System.Null_Address or else Got = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_G : C.size_t with Import, Address => Got;
      begin
         Out_G := 0;
      end;
      Clear_Failure (F);
      if not Big_Ok (B, N) or else (Cap > 0 and then Ops = System.Null_Address) or else Cap > Max_Batch then
         return Status_Bad_Call;
      end if;
      declare
         In_C : constant C_Ops_Cursor with Import, Address => Cursor;
      begin
         if In_C.Len /= Unsigned_64 (N)
           or else In_C.Check /= Unsigned_64 (Records.Cursor_Check (Offset (N)))
           or else In_C.Pos > Unsigned_64 (N)
         then
            return Status_Bad_Call;
         end if;
         Cur := (Pos => Offset (In_C.Pos), Left => U64 (In_C.Left), Len => Offset (N), Check => U64 (In_C.Check));
      end;
      if N = 0 then
         Next_Batch (Empty, Cur, Ops, Cap, Count, Fa);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Next_Batch (Buf, Cur, Ops, Cap, Count, Fa);
         end;
      end if;
      declare
         Out_C : C_Ops_Cursor with Import, Address => Cursor;
         Out_G : C.size_t with Import, Address => Got;
      begin
         Out_C.Pos := Unsigned_64 (Cur.Pos);
         Out_C.Left := Unsigned_64 (Cur.Left);
         Out_G := Count;
      end;
      Store_Failure (F, Fa);
      return Kind_Of (Fa);
   end Ops_Next;

   function Body_Put_Start
     (Result : System.Address; Cap : C.size_t; Typ : Unsigned_32; Seq : Unsigned_64; Written : System.Address)
      return C.int is
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address or else Cap < Bodies.Min_Body or else Typ > 255 then
         return Status_Bad_Call;
      end if;
      declare
         Out_B : Bytes (0 .. Bodies.Min_Body - 1) with Import, Address => Result;
         Out_W : C.size_t with Import, Address => Written;
      begin
         Records.Put_Start (Out_B, 0, Byte (Typ), U64 (Seq));
         Out_W := Bodies.Min_Body;
         return Status_OK;
      end;
   end Body_Put_Start;

   function Base_End_Put
     (Result : System.Address; Cap : C.size_t; E : System.Address; Written : System.Address) return C.int is
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address or else E = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         In_E : constant C_Counts with Import, Address => E;
         Cn   : constant Records.Counts :=
           (Parts      => U64 (In_E.Parts),
            Keys       => U64 (In_E.Keys),
            Objects    => U64 (In_E.Objects),
            Events     => U64 (In_E.Events),
            Next_Event => U64 (In_E.Next_Event));
         Need : constant Offset := Records.Counts_Size (Cn);
         Nw   : Offset;
      begin
         if Cap < C.size_t (Need) then
            return Status_Bad_Call;
         end if;
         declare
            Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
            Out_W : C.size_t with Import, Address => Written;
         begin
            Records.Put_Base_End (Out_B, 0, Cn, Nw);
            Out_W := C.size_t (Nw);
            return Status_OK;
         end;
      end;
   end Base_End_Put;

   function Op_Size (O : System.Address; Size : System.Address) return C.int is
      Op_V : Bodies.Op;
   begin
      if O = System.Null_Address or else Size = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         In_O  : constant C_Op with Import, Address => O;
         Out_S : C.size_t with Import, Address => Size;
      begin
         Out_S := 0;
         if not Op_Of_C (In_O, C.size_t (In_O.Key_Len), C.size_t (In_O.Value_Len), Op_V) then
            return Status_Bad_Call;
         end if;
         Out_S := C.size_t (Bodies.Op_Size (Op_V));
         return Status_OK;
      end;
   end Op_Size;

   function Op_Put
     (Result  : System.Address;
      Cap     : C.size_t;
      O       : System.Address;
      Key     : System.Address;
      Klen    : C.size_t;
      Value   : System.Address;
      Vlen    : C.size_t;
      Hash    : System.Address;
      Hlen    : C.size_t;
      Written : System.Address)
      return C.int
   is
      Op_V : Bodies.Op;
      Nw   : Offset;
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address or else O = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         In_O : C_Op with Import, Address => O;
      begin
         if not Op_Of_C (In_O, Klen, Vlen, Op_V)
           or else (Klen > 0 and then Key = System.Null_Address)
           or else (Vlen > 0 and then Value = System.Null_Address)
         then
            return Status_Bad_Call;
         end if;
         --  A key is for a put or a delete, a value for a put, an inline object and an event, a hash for an inline
         --  and a file object; what the code does not use is not read.
         if (In_O.Code > 2 and then Klen > 0)
           or else (In_O.Code = 2 and then Vlen > 0)
           or else (In_O.Code = 4 and then Vlen > 0)
           or else ((In_O.Code = 3 or else In_O.Code = 4) and then (Hash = System.Null_Address or else Hlen /= 32))
         then
            return Status_Bad_Call;
         end if;
         declare
            Need : constant Offset := Bodies.Op_Size (Op_V);
         begin
            if Cap < C.size_t (Need)
              or else Overlap (Result, C.size_t (Need), Key, Klen)
              or else Overlap (Result, C.size_t (Need), Value, Vlen)
              or else ((In_O.Code = 3 or else In_O.Code = 4) and then Overlap (Result, C.size_t (Need), Hash, Hlen))
            then
               return Status_Bad_Call;
            end if;
            declare
               Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
               K_B   : constant Bytes (0 .. Offset (Klen) - 1) with Import, Address => Key;
               V_B   : constant Bytes (0 .. Offset (Vlen) - 1) with Import, Address => Value;
               H_B   : constant Bytes (0 .. 31) with Import, Address => Hash;
               Out_W : C.size_t with Import, Address => Written;
            begin
               Bodies.Put_Op (Out_B, 0, Op_V, K_B, V_B, H_B, Nw);
               Out_W := C.size_t (Nw);
            end;
            In_O := Op_To_C (Op_V, 0);
            return Status_OK;
         end;
      end;
   end Op_Put;


   --  A stretch that starts at Off and has Len bytes lies in the N bytes of the body.
   function Within_N (Off, Len : Unsigned_64; N : C.size_t) return Boolean
   is (Off <= Unsigned_64 (N) and then Len <= Unsigned_64 (N) - Off);

   --  The stretch lies in the body if the flag says that it is there; if not, it is what a Go that has not set it has:
   --  something that is not too large to be an Offset.
   function Within_Flag (Flag : Unsigned_32; Off, Len : Unsigned_64; N : C.size_t) return Boolean
   is (if Flag /= 0 then Within_N (Off, Len, N) else Off <= Unsigned_64 (N) and then Len <= Unsigned_64 (N));

   function Cursor_Valid (In_C : C_Ckp_Cursor; N : C.size_t) return Boolean is
   begin
      return
        In_C.Len = Unsigned_64 (N)
        and then In_C.Check = Unsigned_64 (Checkpoints.Cursor_Check (Offset (N)))
        and then In_C.Pos <= Unsigned_64 (N)
        and then In_C.Section <= Checkpoints.Section_Done
        and then (In_C.Section /= Checkpoints.Section_Entries or else In_C.Keys_Left > 0)
        and then Within_Flag (In_C.Has_Prev_Key, In_C.Prev_Key_Off, In_C.Prev_Key_Len, N)
        and then Within_Flag (In_C.Viol, In_C.Viol_Key_Off, In_C.Viol_Key_Len, N)
        and then Within_Flag (In_C.Viol, In_C.Viol_Prev_Off, In_C.Viol_Prev_Len, N)
        and then (if In_C.Has_Prev_Hash /= 0
                  then Within_N (In_C.Prev_Hash_Off, Unsigned_64 (Pieces.Hash_Size), N)
                  else In_C.Prev_Hash_Off <= Unsigned_64 (N));
   end Cursor_Valid;

   function Ckp_Of_C (In_C : C_Ckp_Cursor) return Checkpoints.Ck_Cursor
   is (Pos           => Offset (In_C.Pos),
       Section       => U32 (In_C.Section),
       Tables_Left   => U64 (In_C.Tables_Left),
       Keys_Left     => U64 (In_C.Keys_Left),
       Objects_Left  => U64 (In_C.Objects_Left),
       Prev_Table    => U64 (In_C.Prev_Table),
       Prev_Key_Off  => Offset (In_C.Prev_Key_Off),
       Prev_Key_Len  => Offset (In_C.Prev_Key_Len),
       Has_Prev_Key  => U32 (In_C.Has_Prev_Key),
       Viol          => U32 (In_C.Viol),
       Viol_Key_Off  => Offset (In_C.Viol_Key_Off),
       Viol_Key_Len  => Offset (In_C.Viol_Key_Len),
       Viol_Prev_Off => Offset (In_C.Viol_Prev_Off),
       Viol_Prev_Len => Offset (In_C.Viol_Prev_Len),
       Prev_Hash_Off => Offset (In_C.Prev_Hash_Off),
       Has_Prev_Hash => U32 (In_C.Has_Prev_Hash),
       Next_Event    => U64 (In_C.Next_Event),
       Events        => U64 (In_C.Events),
       Len           => Offset (In_C.Len),
       Check         => U64 (In_C.Check));

   function Ckp_To_C (X : Checkpoints.Ck_Cursor) return C_Ckp_Cursor
   is (Pos           => Unsigned_64 (X.Pos),
       Tables_Left   => Unsigned_64 (X.Tables_Left),
       Keys_Left     => Unsigned_64 (X.Keys_Left),
       Objects_Left  => Unsigned_64 (X.Objects_Left),
       Prev_Table    => Unsigned_64 (X.Prev_Table),
       Prev_Key_Off  => Unsigned_64 (X.Prev_Key_Off),
       Prev_Key_Len  => Unsigned_64 (X.Prev_Key_Len),
       Viol_Key_Off  => Unsigned_64 (X.Viol_Key_Off),
       Viol_Key_Len  => Unsigned_64 (X.Viol_Key_Len),
       Viol_Prev_Off => Unsigned_64 (X.Viol_Prev_Off),
       Viol_Prev_Len => Unsigned_64 (X.Viol_Prev_Len),
       Prev_Hash_Off => Unsigned_64 (X.Prev_Hash_Off),
       Next_Event    => Unsigned_64 (X.Next_Event),
       Events        => Unsigned_64 (X.Events),
       Len           => Unsigned_64 (X.Len),
       Check         => Unsigned_64 (X.Check),
       Section       => Unsigned_32 (X.Section),
       Has_Prev_Key  => Unsigned_32 (X.Has_Prev_Key),
       Viol          => Unsigned_32 (X.Viol),
       Has_Prev_Hash => Unsigned_32 (X.Has_Prev_Hash));

   function Ckp_Begin
     (B : System.Address; N : C.size_t; Cursor : System.Address; H : System.Address; F : System.Address) return C.int
   is
      Cur : Checkpoints.Ck_Cursor := Checkpoints.Null_Cursor;
      Hd  : Checkpoints.Head := (Next_Event => 0, Events => 0, Tables => 0);
      Fa  : Failures.Failure := Failures.No_Failure;
   begin
      if Cursor = System.Null_Address or else H = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_C : C_Ckp_Cursor with Import, Address => Cursor;
         Out_H : C_Ckp_Head with Import, Address => H;
      begin
         Out_C := Ckp_To_C (Checkpoints.Null_Cursor);
         Out_H := (Next_Event => 0, Events => 0, Tables => 0);
      end;
      Clear_Failure (F);
      if not Big_Ok (B, N) then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Checkpoints.Ck_Begin (Empty, Cur, Hd, Fa);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Checkpoints.Ck_Begin (Buf, Cur, Hd, Fa);
         end;
      end if;
      declare
         Out_C : C_Ckp_Cursor with Import, Address => Cursor;
         Out_H : C_Ckp_Head with Import, Address => H;
      begin
         Out_C := Ckp_To_C (Cur);
         Out_H :=
           (Next_Event => Unsigned_64 (Hd.Next_Event),
            Events     => Unsigned_64 (Hd.Events),
            Tables     => Unsigned_64 (Hd.Tables));
      end;
      Store_Failure (F, Fa);
      return Kind_Of (Fa);
   end Ckp_Begin;

   type C_Item_Array is array (C.size_t range <>) of C_Ckp_Item with Convention => C;

   function Item_To_C (X : Checkpoints.Ck_Item) return C_Ckp_Item
   is (Id        => Unsigned_64 (X.Id),
       Count     => Unsigned_64 (X.Count),
       Key_Off   => Unsigned_64 (X.Key_Off),
       Key_Len   => Unsigned_64 (X.Key_Len),
       Val_Off   => Unsigned_64 (X.Val_Off),
       Val_Len   => Unsigned_64 (X.Val_Len),
       Hash_Off  => Unsigned_64 (X.Hash_Off),
       Seg       => Unsigned_64 (X.Seg),
       Off       => Unsigned_64 (X.Off),
       Size      => Unsigned_64 (X.Size),
       Kind      => Unsigned_32 (X.Kind),
       Placement => Unsigned_32 (X.Placement));

   --  Reads the elements of Buf that fit in Cap items, or up to the first failure or the end.
   procedure Next_Items
     (Buf     : Bytes;
      Seg_Max : U64;
      Pr      : Params;
      Cur     : in out Checkpoints.Ck_Cursor;
      Items   : System.Address;
      Cap     : C.size_t;
      Count   : out C.size_t;
      Done    : out Boolean;
      Fa      : out Failures.Failure);

   procedure Next_Items
     (Buf     : Bytes;
      Seg_Max : U64;
      Pr      : Params;
      Cur     : in out Checkpoints.Ck_Cursor;
      Items   : System.Address;
      Cap     : C.size_t;
      Count   : out C.size_t;
      Done    : out Boolean;
      Fa      : out Failures.Failure)
   is
      X : Checkpoints.Ck_Item;
   begin
      Count := 0;
      Done := False;
      Fa := Failures.No_Failure;
      if Cap = 0 then
         return;
      end if;
      declare
         Out_Items : C_Item_Array (0 .. Cap - 1) with Import, Address => Items;
      begin
         while Count < Cap and then not Done loop
            Checkpoints.Ck_Next (Buf, Seg_Max, Pr, Cur, X, Done, Fa);
            exit when Fa.Kind /= Failures.Ok;
            if not Done then
               Out_Items (Count) := Item_To_C (X);
               Count := Count + 1;
            end if;
         end loop;
      end;
   end Next_Items;

   function Ckp_Next
     (B       : System.Address;
      N       : C.size_t;
      Seg_Max : Unsigned_64;
      P       : System.Address;
      Cursor  : System.Address;
      Items   : System.Address;
      Cap     : C.size_t;
      Got     : System.Address;
      Done    : System.Address;
      F       : System.Address)
      return C.int
   is
      Pr    : Params;
      Cur   : Checkpoints.Ck_Cursor;
      Fa    : Failures.Failure := Failures.No_Failure;
      Count : C.size_t := 0;
      Fin   : Boolean := False;
   begin
      if Cursor = System.Null_Address
        or else Got = System.Null_Address
        or else Done = System.Null_Address
        or else F = System.Null_Address
      then
         return Status_Bad_Call;
      end if;
      declare
         Out_G : C.size_t with Import, Address => Got;
         Out_D : Unsigned_32 with Import, Address => Done;
      begin
         Out_G := 0;
         Out_D := 0;
      end;
      Clear_Failure (F);
      if not Guard_Big (B, N, P, Pr)
        or else (Cap > 0 and then Items = System.Null_Address)
        or else Cap > Max_Batch
      then
         return Status_Bad_Call;
      end if;
      --  A cursor that was not made for this body is a bad call: the places that it keeps lie in the body, and it is
      --  not in the middle of a table without keys left.
      declare
         In_C : constant C_Ckp_Cursor with Import, Address => Cursor;
      begin
         if not Cursor_Valid (In_C, N) then
            return Status_Bad_Call;
         end if;
         Cur := Ckp_Of_C (In_C);
      end;
      if Cur.Section = Checkpoints.Section_Done then
         declare
            Out_D : Unsigned_32 with Import, Address => Done;
         begin
            Out_D := 1;
         end;
         return Status_OK;
      end if;
      if N = 0 then
         Next_Items (Empty, U64 (Seg_Max), Pr, Cur, Items, Cap, Count, Fin, Fa);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Next_Items (Buf, U64 (Seg_Max), Pr, Cur, Items, Cap, Count, Fin, Fa);
         end;
      end if;
      declare
         Out_C : C_Ckp_Cursor with Import, Address => Cursor;
         Out_G : C.size_t with Import, Address => Got;
         Out_D : Unsigned_32 with Import, Address => Done;
      begin
         Out_C := Ckp_To_C (Cur);
         Out_G := Count;
         Out_D := (if Fin then 1 else 0);
      end;
      Store_Failure (F, Fa);
      return Kind_Of (Fa);
   end Ckp_Next;

   function Ckp_Head_Put
     (Result : System.Address; Cap : C.size_t; H : System.Address; Written : System.Address) return C.int is
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address or else H = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         In_H : constant C_Ckp_Head with Import, Address => H;
         Hd   : constant Checkpoints.Head :=
           (Next_Event => U64 (In_H.Next_Event), Events => U64 (In_H.Events), Tables => U64 (In_H.Tables));
         Need : constant Offset := Checkpoints.Head_Size (Hd);
         Nw   : Offset;
      begin
         if Cap < C.size_t (Need) then
            return Status_Bad_Call;
         end if;
         declare
            Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
            Out_W : C.size_t with Import, Address => Written;
         begin
            Checkpoints.Put_Head (Out_B, 0, Hd, Nw);
            Out_W := C.size_t (Nw);
            return Status_OK;
         end;
      end;
   end Ckp_Head_Put;

   function Ckp_Table_Put
     (Result : System.Address; Cap : C.size_t; Id : Unsigned_32; Count : Unsigned_64; Written : System.Address)
      return C.int is
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address or else Id = 0 then
         return Status_Bad_Call;
      end if;
      declare
         T    : constant Checkpoints.Table_Head := (Id => U32 (Id), Count => U64 (Count));
         Need : constant Offset := Checkpoints.Th_Size (T);
         Nw   : Offset;
      begin
         if Cap < C.size_t (Need) then
            return Status_Bad_Call;
         end if;
         declare
            Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
            Out_W : C.size_t with Import, Address => Written;
         begin
            Checkpoints.Put_Th (Out_B, 0, T, Nw);
            Out_W := C.size_t (Nw);
            return Status_OK;
         end;
      end;
   end Ckp_Table_Put;

   function Ckp_Entry_Put
     (Result  : System.Address;
      Cap     : C.size_t;
      Key     : System.Address;
      Klen    : C.size_t;
      Value   : System.Address;
      Vlen    : C.size_t;
      Written : System.Address)
      return C.int is
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address
        or else Klen > Pieces.Max_Key
        or else Vlen > Max_Len
        or else (Klen > 0 and then Key = System.Null_Address)
        or else (Vlen > 0 and then Value = System.Null_Address)
      then
         return Status_Bad_Call;
      end if;
      declare
         Need : constant Offset :=
           Checkpoints.En_Size (Checkpoints.Entry_Head'(Key_Len => Offset (Klen), Val_Len => Offset (Vlen)));
         Nw   : Offset;
      begin
         if Cap < C.size_t (Need)
           or else Overlap (Result, C.size_t (Need), Key, Klen)
           or else Overlap (Result, C.size_t (Need), Value, Vlen)
         then
            return Status_Bad_Call;
         end if;
         declare
            Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
            K_B   : constant Bytes (0 .. Offset (Klen) - 1) with Import, Address => Key;
            V_B   : constant Bytes (0 .. Offset (Vlen) - 1) with Import, Address => Value;
            Out_W : C.size_t with Import, Address => Written;
         begin
            Checkpoints.Put_En (Out_B, 0, K_B, 0, Offset (Klen), V_B, 0, Offset (Vlen), Nw);
            Out_W := C.size_t (Nw);
            return Status_OK;
         end;
      end;
   end Ckp_Entry_Put;

   function Ckp_Object_Put
     (Result    : System.Address;
      Cap       : C.size_t;
      Hash      : System.Address;
      Hlen      : C.size_t;
      Placement : Unsigned_32;
      Seg       : Unsigned_64;
      Off       : Unsigned_64;
      Size      : Unsigned_64;
      Written   : System.Address)
      return C.int is
   begin
      if Written = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_W : C.size_t with Import, Address => Written;
      begin
         Out_W := 0;
      end;
      if Result = System.Null_Address or else Hash = System.Null_Address or else Hlen /= 32 then
         return Status_Bad_Call;
      end if;
      declare
         T    : constant Checkpoints.Tail :=
           (Placement => Byte (Placement and 255), Seg => U64 (Seg), Off => U64 (Off), Size => U64 (Size));
      begin
         if Placement > 2 or else not Checkpoints.Tail_Valid (T) then
            return Status_Bad_Call;
         end if;
         declare
            Need : constant Offset := Pieces.Hash_Size + Checkpoints.Tail_Size (T);
            Nw   : Offset;
         begin
            if Cap < C.size_t (Need) or else Overlap (Result, C.size_t (Need), Hash, Hlen) then
               return Status_Bad_Call;
            end if;
            declare
               Out_B : Bytes (0 .. Need - 1) with Import, Address => Result;
               H_B   : constant Bytes (0 .. 31) with Import, Address => Hash;
               Out_W : C.size_t with Import, Address => Written;
            begin
               Checkpoints.Put_Obj (Out_B, 0, H_B, 0, T, Nw);
               Out_W := C.size_t (Nw);
               return Status_OK;
            end;
         end;
      end;
   end Ckp_Object_Put;

   function Abi (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 1 =>
            return Unsigned_64 (C_Params'Size / System.Storage_Unit);

         when 2 =>
            return Unsigned_64 (C_Failure'Size / System.Storage_Unit);

         when 3 =>
            return Unsigned_64 (C_Seg_Header'Size / System.Storage_Unit);

         when 4 =>
            return Unsigned_64 (C_Head_Slot'Size / System.Storage_Unit);

         when 5 =>
            return Unsigned_64 (C_Ckp_Header'Size / System.Storage_Unit);

         when 6 =>
            return Unsigned_64 (Failures.Reason'Pos (Failures.Reason'Last) + 1);

         when 7 =>
            return Unsigned_64 (C_Op'Size / System.Storage_Unit);

         when 8 =>
            return Unsigned_64 (C_Body_Info'Size / System.Storage_Unit);

         when 9 =>
            return Unsigned_64 (C_Ops_Cursor'Size / System.Storage_Unit);

         when 10 =>
            return Unsigned_64 (C_Counts'Size / System.Storage_Unit);

         when 11 =>
            return Unsigned_64 (C_Ckp_Head'Size / System.Storage_Unit);

         when 12 =>
            return Unsigned_64 (C_Ckp_Cursor'Size / System.Storage_Unit);

         when 13 =>
            return Unsigned_64 (C_Ckp_Item'Size / System.Storage_Unit);

         when 14 .. 16 =>
            return Decide.Abi_Size (What);

         when 17 .. 19 =>
            return C_Salvage.Abi_Size (What);

         when 20 .. 30 =>
            return C_Write.Abi_Size (What);

         when 31 .. 33 =>
            return C_Compact.Abi_Size (What);

         when others =>
            return 0;
      end case;
   end Abi;

   function Nop (N : C.size_t) return C.size_t
   is (N + 1);
end Core.C_API;
