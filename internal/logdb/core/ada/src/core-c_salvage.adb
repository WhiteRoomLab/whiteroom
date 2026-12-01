with Core.Failures;
with Core.Headers;
with Core.Le;
with Core.Salvage;

package body Core.C_Salvage with SPARK_Mode => Off is
   use type C.size_t;
   use type System.Address;
   use type Failures.Failure_Kind;
   use type Salvage.Decision;

   Status_OK       : constant C.int := C_API.Status_OK;
   Status_Bad_Call : constant C.int := C_API.Status_Bad_Call;

   Empty : constant Bytes (0 .. -1) := [others => 0];

   Zero_Failure : constant C_API.C_Failure :=
     (Kind => 0, Code => 0, Args => [others => 0], Span_Off => [others => 0], Span_Len => [others => 0],
      File_Offset => 0);

   Zero_Segment : constant C_Salvage_Segment :=
     (Salt => 0, First_Seq => 0, Q_Seq => 0, Decision => 0, Reserved => 0, Why => Zero_Failure);

   Zero_Event : constant C_Salvage_Event :=
     (Off        => 0,
      Len        => 0,
      Pad        => 0,
      Seq        => 0,
      Part       => 0,
      Counts     => (Parts => 0, Keys => 0, Objects => 0, Events => 0, Next_Event => 0),
      Op_Count   => 0,
      Lost_First => 0,
      Lost_Last  => 0,
      Ev_Lo      => 0,
      Ev_Hi      => 0,
      Q_Seq      => 0,
      Q_Part     => 0,
      Last_Ev    => 0,
      Body_Len   => 0,
      Crc        => 0,
      Kind       => 0,
      Typ        => 0,
      Lost       => 0,
      Was_Base   => 0,
      Q_Base     => 0,
      Reserved   => 0,
      Why        => Zero_Failure);

   function Read_Params (A : System.Address; P : out Params) return Boolean;

   function Read_Ctx (A : System.Address; X : out Salvage.Context) return Boolean;

   procedure Write_Ctx (A : System.Address; X : Salvage.Context);

   function Flag (V : Boolean) return Unsigned_32
   is (if V then 1 else 0);

   function To_C (X : Failures.Failure) return C_API.C_Failure
   is (C_API.C_Failure'
         (Kind        => Unsigned_32 (Failures.Failure_Kind'Pos (X.Kind)),
          Code        => Unsigned_32 (Failures.Reason'Pos (X.Code)),
          Args        =>
            [Unsigned_64 (X.Args (1)), Unsigned_64 (X.Args (2)), Unsigned_64 (X.Args (3)), Unsigned_64 (X.Args (4))],
          Span_Off    => [Unsigned_64 (X.Span_Off (1)), Unsigned_64 (X.Span_Off (2))],
          Span_Len    => [Unsigned_64 (X.Span_Len (1)), Unsigned_64 (X.Span_Len (2))],
          File_Offset => Integer_64 (X.File_Offset)));

   function Read_Params (A : System.Address; P : out Params) return Boolean is
   begin
      P := (Current => 1, Max_Body => 9);
      if A = System.Null_Address then
         return False;
      end if;
      declare
         In_P : constant C_API.C_Params with Import, Address => A;
      begin
         P := (Current => U32 (In_P.Current), Max_Body => U32 (In_P.Max_Body));
      end;
      return Valid (P);
   end Read_Params;

   --  The buffers of the variable-length formats are looked at up to Max_Len bytes, which the proof covers.
   function Big_Ok (B : System.Address; N : C.size_t) return Boolean
   is (N <= Max_Len and then (N = 0 or else B /= System.Null_Address));

   --  The context at A, if a call of wr_salvage_begin made it: its numbers are in the range that the core looks at.
   function Read_Ctx (A : System.Address; X : out Salvage.Context) return Boolean is
   begin
      X := Salvage.Begin_Context (0, False, 0);
      declare
         In_C : constant C_Salvage with Import, Address => A;
      begin
         if In_C.Tag /= Context_Tag
           or else In_C.Base > 1
           or else In_C.Use_Ck > 1
           or else In_C.Last > 1
           or else In_C.Len > Max_Len
           or else In_C.Pos > Max_Len
         then
            return False;
         end if;
         X :=
           (Q       =>
              (Gen  => U64 (In_C.Gen),
               Seq  => U64 (In_C.Seq),
               Base => In_C.Base = 1,
               Part => U64 (In_C.Part)),
            Use_Ck  => In_C.Use_Ck = 1,
            Ck_Seq  => U64 (In_C.Ck_Seq),
            Last_Ev => U64 (In_C.Last_Ev),
            Salt    => U64 (In_C.Salt),
            Pos     => Offset (In_C.Pos),
            Len     => Offset (In_C.Len),
            Last    => In_C.Last = 1,
            Check   => U64 (In_C.Check));
      end;
      return True;
   end Read_Ctx;

   procedure Write_Ctx (A : System.Address; X : Salvage.Context) is
      Out_C : C_Salvage with Import, Address => A;
   begin
      Out_C :=
        (Tag      => Context_Tag,
         Gen      => Unsigned_64 (X.Q.Gen),
         Seq      => Unsigned_64 (X.Q.Seq),
         Part     => Unsigned_64 (X.Q.Part),
         Ck_Seq   => Unsigned_64 (X.Ck_Seq),
         Last_Ev  => Unsigned_64 (X.Last_Ev),
         Salt     => Unsigned_64 (X.Salt),
         Pos      => Unsigned_64 (X.Pos),
         Len      => Unsigned_64 (X.Len),
         Check    => Unsigned_64 (X.Check),
         Base     => Flag (X.Q.Base),
         Use_Ck   => Flag (X.Use_Ck),
         Last     => Flag (X.Last),
         Reserved => 0);
   end Write_Ctx;

   function Salvage_Begin (Ctx : System.Address; Gen : Unsigned_64; Use_Ck : Unsigned_32; Ck_Seq : Unsigned_64)
      return C.int is
   begin
      if Ctx = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_C : C_Salvage with Import, Address => Ctx;
      begin
         Out_C :=
           (Tag      => Context_Tag,
            Gen      => 0,
            Seq      => 0,
            Part     => 0,
            Ck_Seq   => 0,
            Last_Ev  => 0,
            Salt     => 0,
            Pos      => 0,
            Len      => 0,
            Check    => 0,
            Base     => 0,
            Use_Ck   => 0,
            Last     => 0,
            Reserved => 0);
         if Use_Ck > 1 then
            Out_C.Tag := 0;
            return Status_Bad_Call;
         end if;
      end;
      Write_Ctx (Ctx, Salvage.Begin_Context (U64 (Gen), Use_Ck = 1, U64 (Ck_Seq)));
      return Status_OK;
   end Salvage_Begin;

   function Salvage_Fit
     (Present   : Unsigned_32;
      B         : System.Address;
      N         : C.size_t;
      P         : System.Address;
      Ck        : System.Address;
      Use_Ck    : System.Address;
      Frame_Len : System.Address;
      F         : System.Address)
      return C.int
   is
      Pr  : Params;
      Use_V : Boolean;
      Nw  : Offset;
      Fl  : Failures.Failure := Failures.No_Failure;
   begin
      if Use_Ck = System.Null_Address or else Frame_Len = System.Null_Address or else F = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_U : Unsigned_32 with Import, Address => Use_Ck;
         Out_L : C.size_t with Import, Address => Frame_Len;
         Out_F : C_API.C_Failure with Import, Address => F;
      begin
         Out_U := 0;
         Out_L := 0;
         Out_F := Zero_Failure;
      end;
      if Ck = System.Null_Address
        or else Present > 1
        or else (Present = 1 and then not Big_Ok (B, N))
        or else not Read_Params (P, Pr)
      then
         return Status_Bad_Call;
      end if;
      declare
         In_Ck : constant C_API.C_Ckp_Header with Import, Address => Ck;
      begin
         if Present = 0 or else N = 0 then
            Salvage.Checkpoint_Fit
              (Present = 1, Empty, Pr, U64 (In_Ck.Gen), U64 (In_Ck.Seg), U64 (In_Ck.Seq), U64 (In_Ck.Off),
               U32 (In_Ck.Rec_Crc), Use_V, Nw, Fl);
         else
            declare
               Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
            begin
               Salvage.Checkpoint_Fit
                 (True, Buf, Pr, U64 (In_Ck.Gen), U64 (In_Ck.Seg), U64 (In_Ck.Seq), U64 (In_Ck.Off),
                  U32 (In_Ck.Rec_Crc), Use_V, Nw, Fl);
            end;
         end if;
      end;
      declare
         Out_U : Unsigned_32 with Import, Address => Use_Ck;
         Out_L : C.size_t with Import, Address => Frame_Len;
         Out_F : C_API.C_Failure with Import, Address => F;
      begin
         Out_U := Flag (Use_V);
         Out_L := C.size_t (Nw);
         Out_F := To_C (Fl);
      end;
      return C.int (Failures.Failure_Kind'Pos (Fl.Kind));
   end Salvage_Fit;

   function Salvage_Segment
     (Ctx   : System.Address;
      B     : System.Address;
      N     : C.size_t;
      P     : System.Address;
      Index : Unsigned_64;
      Last  : Unsigned_32;
      Seg   : System.Address)
      return C.int
   is
      Pr   : Params;
      X    : Salvage.Context;
      D    : Salvage.Decision;
      Salt : U64;
      Fseq : U64;
      Fl   : Failures.Failure := Failures.No_Failure;
   begin
      if Seg = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_S : C_Salvage_Segment with Import, Address => Seg;
      begin
         Out_S := Zero_Segment;
      end;
      if Ctx = System.Null_Address
        or else Last > 1
        or else not Big_Ok (B, N)
        or else not Read_Params (P, Pr)
        or else not Read_Ctx (Ctx, X)
      then
         return Status_Bad_Call;
      end if;
      if N = 0 then
         Salvage.Segment_Header (Empty, Pr, U64 (Index), Last = 1, X, D, Salt, Fseq, Fl);
      else
         declare
            Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
         begin
            Salvage.Segment_Header (Buf, Pr, U64 (Index), Last = 1, X, D, Salt, Fseq, Fl);
         end;
      end if;
      Write_Ctx (Ctx, X);
      declare
         Out_S : C_Salvage_Segment with Import, Address => Seg;
      begin
         Out_S :=
           (Salt      => Unsigned_64 (Salt),
            First_Seq => Unsigned_64 (Fseq),
            Q_Seq     => Unsigned_64 (X.Q.Seq),
            Decision  => Unsigned_32 (Salvage.Decision'Pos (D)),
            Reserved  => 0,
            Why       => To_C (Fl));
      end;
      if D = Salvage.Version_Error then
         return C.int (Failures.Failure_Kind'Pos (Failures.Version));
      end if;
      return Status_OK;
   end Salvage_Segment;

   function Salvage_Next
     (Ctx : System.Address; B : System.Address; N : C.size_t; P : System.Address; Ev : System.Address) return C.int
   is
      Pr : Params;
      X  : Salvage.Context;
      E  : Salvage.Event;
   begin
      if Ev = System.Null_Address then
         return Status_Bad_Call;
      end if;
      declare
         Out_E : C_Salvage_Event with Import, Address => Ev;
      begin
         Out_E := Zero_Event;
      end;
      if Ctx = System.Null_Address
        or else not Big_Ok (B, N)
        or else not Read_Params (P, Pr)
        or else not Read_Ctx (Ctx, X)
      then
         return Status_Bad_Call;
      end if;
      --  A context that scans has the header of its segment, whose salt it has.
      if X.Len /= Offset (N)
        or else X.Check /= Salvage.Check_Of (Offset (N))
        or else X.Pos > X.Len
        or else N < C.size_t (Headers.Seg_Size)
      then
         return Status_Bad_Call;
      end if;
      declare
         Buf : constant Bytes (0 .. Offset (N) - 1) with Import, Address => B;
      begin
         if Le.Get64 (Buf, 40) /= X.Salt then
            return Status_Bad_Call;
         end if;
         Salvage.Next (Buf, Pr, X, E);
      end;
      Write_Ctx (Ctx, X);
      declare
         Out_E : C_Salvage_Event with Import, Address => Ev;
      begin
         Out_E :=
           (Off        => Unsigned_64 (E.Off),
            Len        => Unsigned_64 (E.Len),
            Pad        => Unsigned_64 (E.Pad),
            Seq        => Unsigned_64 (E.Info.Seq),
            Part       => Unsigned_64 (E.Info.Part),
            Counts     =>
              (Parts      => Unsigned_64 (E.Info.Ends.Parts),
               Keys       => Unsigned_64 (E.Info.Ends.Keys),
               Objects    => Unsigned_64 (E.Info.Ends.Objects),
               Events     => Unsigned_64 (E.Info.Ends.Events),
               Next_Event => Unsigned_64 (E.Info.Ends.Next_Event)),
            Op_Count   => Unsigned_64 (E.Info.Op_Count),
            Lost_First => Unsigned_64 (E.Lost_First),
            Lost_Last  => Unsigned_64 (E.Lost_Last),
            Ev_Lo      => Unsigned_64 (E.Ev_Lo),
            Ev_Hi      => Unsigned_64 (E.Ev_Hi),
            Q_Seq      => Unsigned_64 (E.Q.Seq),
            Q_Part     => Unsigned_64 (E.Q.Part),
            Last_Ev    => Unsigned_64 (E.Last_Ev),
            Body_Len   => Unsigned_32 (E.Body_Len),
            Crc        => Unsigned_32 (E.Crc),
            Kind       => Unsigned_32 (Salvage.Event_Kind'Pos (E.Kind)),
            Typ        => Unsigned_32 (E.Info.Typ),
            Lost       => Flag (E.Lost),
            Was_Base   => Flag (E.Was_Base),
            Q_Base     => Flag (E.Q.Base),
            Reserved   => 0,
            Why        => To_C (E.Why));
      end;
      return Status_OK;
   end Salvage_Next;

   function Abi_Size (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 17 =>
            return Unsigned_64 (C_Salvage'Size / System.Storage_Unit);

         when 18 =>
            return Unsigned_64 (C_Salvage_Segment'Size / System.Storage_Unit);

         when 19 =>
            return Unsigned_64 (C_Salvage_Event'Size / System.Storage_Unit);

         when others =>
            return 0;
      end case;
   end Abi_Size;
end Core.C_Salvage;
