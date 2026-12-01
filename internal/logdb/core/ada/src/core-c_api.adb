with Core.Crc;
with Core.Failures;
with Core.Headers;
with Core.Varint;

package body Core.C_API with SPARK_Mode => Off is
   use type C.size_t;
   use type System.Address;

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

   function Crc32c (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int is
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
            Out_V := Crc.Update (U32 (Init), B);
            return Status_OK;
         end;
      end;
   end Crc32c;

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

         when others =>
            return 0;
      end case;
   end Abi;

   function Nop (N : C.size_t) return C.size_t
   is (N + 1);
end Core.C_API;
