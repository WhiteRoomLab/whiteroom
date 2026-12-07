with Core.C_API;
with Core.C_Compact;
with Core.Ckpt_Order;
with Core.Compact_Order;
with Core.Failures;
with Core.Write_Order;

package body Core.C_Write with SPARK_Mode => Off is
   use Core.Write_Model;
   use Core.Write_Order;
   use type C.int;
   use type C.size_t;
   use type System.Address;
   use type Failures.I64;
   use type Ckpt_Order.Ckpt_Phase;

   Status_OK       : constant C.int := C_API.Status_OK;
   Status_Bad_Call : constant C.int := C_API.Status_Bad_Call;

   Zero_Instr : constant C_Instr :=
     (Kind   => 0,
      Role   => 0,
      What   => 0,
      Point  => 0,
      Ignore => 0,
      Count  => 0,
      Index  => 0,
      Gen    => 0,
      Seg    => 0,
      First  => 0,
      Off    => 0,
      Size   => 0);

   Check_Word : constant := Context_Words - 1;

   --  The words that Go does not look at: a field of the context in each, then zeros, then the check.
   Used_Words : constant := 18;

   W_Phase  : constant := 0;
   W_Flags  : constant := 1;
   W_Gen    : constant := 2;
   W_Index  : constant := 3;
   W_First  : constant := 4;
   W_End    : constant := 5;
   W_Ver    : constant := 6;
   W_Cut    : constant := 7;
   W_Torn   : constant := 8;
   W_I      : constant := 9;
   W_T      : constant := 10;
   W_D      : constant := 11;
   W_Work   : constant := 12;
   W_Known  : constant := 13;
   W_Print  : constant := 17;
   Flag_Max : constant := 2048;

   Seed : constant U64 := 16#CBF2_9CE4_8422_2325#;

   function Mix (H : U64; V : U64) return U64
   is ((H xor V) * 16#0000_0100_0000_01B3#);

   function Flag (B : Boolean) return Unsigned_64
   is (if B then 1 else 0);

   function Flag32 (B : Boolean) return Unsigned_32
   is (if B then 1 else 0);

   function Pack_Signed (V : I64) return Unsigned_64;

   function Pack_Signed (V : I64) return Unsigned_64 is
   begin
      if V < 0 then
         return Unsigned_64'Last - Unsigned_64 (-(V + 1));
      end if;
      return Unsigned_64 (V);
   end Pack_Signed;

   function Params_Print (P : Params) return U64
   is (Mix (Mix (Seed, U64 (P.Current)), U64 (P.Max_Body)));

   function Read_Params (A : System.Address; P : out Params) return Boolean;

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

   --  The numbers of a commit, as Go passes them with every call of it. False if one is not valid.
   function Read_Commit (A : System.Address; X : out Commit_In) return Boolean;

   function Read_Commit (A : System.Address; X : out Commit_In) return Boolean is
   begin
      X := Null_Commit;
      if A = System.Null_Address then
         return False;
      end if;
      declare
         In_C : constant C_Commit_In with Import, Address => A;
      begin
         if In_C.N > Max_Len
           or else In_C.Frame_Len < 1
           or else In_C.Frame_Len > Max_Frame_Len
           or else In_C.Stopped > 1
           or else In_C.Reserved /= 0
         then
            return False;
         end if;
         X :=
           (N          => Offset (In_C.N),
            Frame_Len  => Offset (In_C.Frame_Len),
            Seq        => U64 (In_C.Seq),
            Limit      => I64 (In_C.Limit),
            Go_Stopped => In_C.Stopped = 1);
      end;
      return True;
   end Read_Commit;

   type C_Dir_Entries is array (Offset range <>) of C_Dir_Entry;

   --  The table that Go passes: each entry is a byte and the index of the first object in it. False if one is not
   --  valid. Whether the table fits the objects is for Table_Ok, which the caller asks.
   procedure Read_Table (Dirs : System.Address; Tab : out Dir_Table; Ok : out Boolean);

   procedure Read_Table (Dirs : System.Address; Tab : out Dir_Table; Ok : out Boolean) is
      Seen : Dir_Set := No_Dirs;
   begin
      Ok := True;
      if Tab'Length = 0 then
         return;
      end if;
      declare
         In_D : constant C_Dir_Entries (Tab'Range) with Import, Address => Dirs;
      begin
         for I in Tab'Range loop
            Tab (I) := (Dir => 0, First => 0);
            if In_D (I).Dir > 255 or else In_D (I).Reserved /= 0 or else In_D (I).First > Max_Len then
               Ok := False;
               return;
            end if;
            Tab (I) := (Dir => Byte (In_D (I).Dir), First => Offset (In_D (I).First));
            if Seen (Tab (I).Dir) then
               Ok := False;
               return;
            end if;
            Seen := With_Dir (Seen, Tab (I).Dir);
         end loop;
      end;
   end Read_Table;

   --  A number that identifies the commit and its table of directories: a context of a commit is used only with them.
   function Print_Of (X : Commit_In; Tab : Dir_Table) return U64;

   function Print_Of (X : Commit_In; Tab : Dir_Table) return U64 is
      H : U64 := Seed;
   begin
      H := Mix (H, U64 (X.N));
      H := Mix (H, U64 (X.Frame_Len));
      H := Mix (H, X.Seq);
      H := Mix (H, U64 (Pack_Signed (X.Limit)));
      H := Mix (H, (if X.Go_Stopped then 1 else 0));
      H := Mix (H, U64 (Tab'Length));
      for I in Tab'Range loop
         H := Mix (H, U64 (Tab (I).Dir));
         H := Mix (H, U64 (Tab (I).First));
      end loop;
      return (if H = 0 then 1 else H);
   end Print_Of;

   procedure To_Words (C : Context; Print : U64; P : Params; W : out C_Words);

   procedure To_Words (C : Context; Print : U64; P : Params; W : out C_Words) is
      H : U64 := Params_Print (P);
   begin
      W := [others => 0];
      W (W_Phase) := Unsigned_64 (Phase_Kind'Pos (C.Phase));
      W (W_Flags) :=
        Flag (C.Stopped)
        + 2 * Flag (C.Seg_Recs)
        + 4 * Flag (C.Hdr_Durable)
        + 8 * Flag (C.Name_Durable)
        + 16 * Flag (C.Objs_Dirty)
        + 32 * Flag (C.Work_Synced)
        + 64 * Flag (C.Log_Synced)
        + 128 * Flag (C.Rec_Synced)
        + 256 * Flag (C.Frame_Dirty)
        + 512 * Flag (C.Clean_Remove)
        + 1024 * Flag (C.Clean_Stop);
      W (W_Gen) := Unsigned_64 (C.Seg_Gen);
      W (W_Index) := Unsigned_64 (C.Seg_Index);
      W (W_First) := Unsigned_64 (C.Seg_First);
      W (W_End) := Unsigned_64 (C.Seg_End);
      W (W_Ver) := Unsigned_64 (C.Seg_Ver);
      W (W_Cut) := Pack_Signed (C.Cut);
      W (W_Torn) := Unsigned_64 (C.Torn);
      W (W_I) := Unsigned_64 (C.I);
      W (W_T) := Unsigned_64 (C.T);
      W (W_D) := Unsigned_64 (C.D);
      W (W_Work) := Unsigned_64 (Role_Kind'Pos (C.Work));
      for B in Byte loop
         if C.Known (B) then
            declare
               Word : constant Natural := W_Known + Natural (B) / 64;
            begin
               W (Word) := W (Word) or Shift_Left (1, Natural (B) mod 64);
            end;
         end if;
      end loop;
      W (W_Print) := Unsigned_64 (Print);
      for I in 0 .. Check_Word - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      W (Check_Word) := Unsigned_64 (H);
   end To_Words;

   --  False if a word is out of its range, or the check does not match what was written for these params. Print is
   --  the number of the commit that the context is for, or 0.
   function Of_Words (W : C_Words; P : Params; Print : out U64; C : out Context) return Boolean;

   function Of_Words (W : C_Words; P : Params; Print : out U64; C : out Context) return Boolean is
      H  : U64 := Params_Print (P);
      Ok : Boolean := True;

      function Off_Of (V : Unsigned_64) return Offset;
      function Sig_Of (V : Unsigned_64) return I64;
      function U32_Of (V : Unsigned_64) return U32;

      function Off_Of (V : Unsigned_64) return Offset is
      begin
         if V > Max_Len then
            Ok := False;
            return 0;
         end if;
         return Offset (V);
      end Off_Of;

      function Sig_Of (V : Unsigned_64) return I64 is
      begin
         if V = Unsigned_64'Last then
            return -1;
         elsif V > Max_Len then
            Ok := False;
            return -1;
         end if;
         return I64 (V);
      end Sig_Of;

      function U32_Of (V : Unsigned_64) return U32 is
      begin
         if V > Unsigned_64 (U32'Last) then
            Ok := False;
            return 0;
         end if;
         return U32 (V);
      end U32_Of;
   begin
      C := Null_Context;
      Print := 0;
      for I in 0 .. Check_Word - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      if Unsigned_64 (H) /= W (Check_Word) then
         return False;
      end if;
      for I in Used_Words .. Check_Word - 1 loop
         if W (I) /= 0 then
            return False;
         end if;
      end loop;
      if W (W_Phase) > Unsigned_64 (Phase_Kind'Pos (Phase_Kind'Last))
        or else W (W_Flags) >= Flag_Max
        or else W (W_Work) > Unsigned_64 (Role_Kind'Pos (Role_Kind'Last))
      then
         return False;
      end if;
      C.Phase := Phase_Kind'Val (W (W_Phase));
      C.Stopped := W (W_Flags) mod 2 = 1;
      C.Seg_Recs := (W (W_Flags) / 2) mod 2 = 1;
      C.Hdr_Durable := (W (W_Flags) / 4) mod 2 = 1;
      C.Name_Durable := (W (W_Flags) / 8) mod 2 = 1;
      C.Objs_Dirty := (W (W_Flags) / 16) mod 2 = 1;
      C.Work_Synced := (W (W_Flags) / 32) mod 2 = 1;
      C.Log_Synced := (W (W_Flags) / 64) mod 2 = 1;
      C.Rec_Synced := (W (W_Flags) / 128) mod 2 = 1;
      C.Frame_Dirty := (W (W_Flags) / 256) mod 2 = 1;
      C.Clean_Remove := (W (W_Flags) / 512) mod 2 = 1;
      C.Clean_Stop := (W (W_Flags) / 1024) mod 2 = 1;
      C.Seg_Gen := U64 (W (W_Gen));
      C.Seg_Index := U64 (W (W_Index));
      C.Seg_First := U64 (W (W_First));
      C.Seg_End := Off_Of (W (W_End));
      C.Seg_Ver := U32_Of (W (W_Ver));
      C.Cut := Sig_Of (W (W_Cut));
      C.Torn := U64 (W (W_Torn));
      C.I := Off_Of (W (W_I));
      C.T := Off_Of (W (W_T));
      C.D := Off_Of (W (W_D));
      C.Work := Role_Kind'Val (W (W_Work));
      for B in Byte loop
         C.Known (B) := (Shift_Right (W (W_Known + Natural (B) / 64), Natural (B) mod 64)) mod 2 = 1;
      end loop;
      Print := U64 (W (W_Print));
      return Ok;
   end Of_Words;

   procedure Store_Instr (A : System.Address; X : Instr) is
      Out_I : C_Instr with Import, Address => A;
   begin
      Out_I :=
        (Kind   => Unsigned_32 (Instr_Kind'Pos (X.Kind)),
         Role   => Unsigned_32 (Role_Kind'Pos (X.Role)),
         What   => Unsigned_32 (What_Kind'Pos (X.What)),
         Point  => Unsigned_32 (Point_Kind'Pos (X.Point)),
         Ignore => Flag32 (X.Ignore),
         Count  => Flag32 (X.Count),
         Index  => Unsigned_64 (X.Index),
         Gen    => Unsigned_64 (X.Gen),
         Seg    => Unsigned_64 (X.Seg),
         First  => Unsigned_64 (X.First),
         Off    => Integer_64 (X.Off),
         Size   => Integer_64 (X.Size));
   end Store_Instr;

   procedure Clear_Instr (A : System.Address) is
      Out_I : C_Instr with Import, Address => A;
   begin
      Out_I := Zero_Instr;
   end Clear_Instr;

   --  The context, sealed for the commit that it is in (Print) or for none (0), goes to Go.
   procedure Store_Context (A : System.Address; C : Context; Print : U64; P : Params);

   procedure Store_Context (A : System.Address; C : Context; Print : U64; P : Params) is
      Out_W : C_Writer with Import, Address => A;
      Nw    : C_Words;
   begin
      To_Words (C, Print, P, Nw);
      Out_W.W := Nw;
   end Store_Context;

   --  The context that Go holds, which must be one that the core wrote for these params and has no operation running.
   function Idle_Context (W : System.Address; P : Params; C : out Context) return Boolean;

   function Idle_Context (W : System.Address; P : Params; C : out Context) return Boolean is
      Print : U64;
   begin
      C := Null_Context;
      if W = System.Null_Address then
         return False;
      end if;
      declare
         In_W : constant C_Writer with Import, Address => W;
      begin
         return
           Of_Words (In_W.W, P, Print, C)
           and then C.Phase = Ph_Idle
           and then Print = 0
           and then Valid_Ctx (C, (P => P, Commit => Null_Commit), Empty_Table);
      end;
   end Idle_Context;

   function Write_Open (W : System.Address; P : System.Address; O : System.Address; Ins : System.Address) return C.int
   is
      Pr    : Params;
      Ctx   : Context;
      Out_I : Instr;
   begin
      if W /= System.Null_Address then
         declare
            Out_W : C_Writer with Import, Address => W;
         begin
            Out_W.W := [others => 0];
         end;
      end if;
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Instr (Ins);
      if W = System.Null_Address or else O = System.Null_Address or else not Read_Params (P, Pr) then
         return Status_Bad_Call;
      end if;
      declare
         In_O : constant C_Open_In with Import, Address => O;
         X    : Open_In;
      begin
         if In_O.End_Off > Max_Len
           or else In_O.Cut < -1
           or else In_O.Cut > Integer_64 (Max_Len)
           or else In_O.Has_Records > 1
           or else In_O.Version = 0
         then
            return Status_Bad_Call;
         end if;
         X :=
           (Gen         => U64 (In_O.Gen),
            Index       => U64 (In_O.Index),
            First       => U64 (In_O.First),
            End_Off     => Offset (In_O.End_Off),
            Cut         => I64 (In_O.Cut),
            Torn        => U64 (In_O.Torn),
            Version     => U32 (In_O.Version),
            Has_Records => In_O.Has_Records = 1);
         if not Open_In_Ok (X) then
            return Status_Bad_Call;
         end if;
         Begin_Open (Ctx, (P => Pr, Commit => Null_Commit), X, Out_I);
      end;
      Store_Context (W, Ctx, 0, Pr);
      Store_Instr (Ins, Out_I);
      return Status_OK;
   end Write_Open;

   --  What Begin_Commit and Next need: the numbers and the table of a commit, checked and read from Go's memory.
   function Write_Commit
     (W    : System.Address;
      P    : System.Address;
      X    : System.Address;
      Dirs : System.Address;
      N    : C.size_t;
      Ins  : System.Address)
      return C.int
   is
      Pr     : Params;
      Ctx    : Context;
      Cm     : Commit_In;
      Out_I  : Instr;
      Status : C.int := Status_Bad_Call;
   begin
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Instr (Ins);
      if W = System.Null_Address
        or else N > Max_Dirs
        or else (N > 0 and then Dirs = System.Null_Address)
        or else not Read_Params (P, Pr)
        or else not Read_Commit (X, Cm)
        or else not Idle_Context (W, Pr, Ctx)
      then
         return Status_Bad_Call;
      end if;

      declare
         Inp : constant Inputs := (P => Pr, Commit => Cm);

         procedure Go (Tab : Dir_Table);

         procedure Go (Tab : Dir_Table) is
            Print : constant U64 := Print_Of (Cm, Tab);
         begin
            if not Table_Ok (Tab, Cm.N)
              or else Ctx.Seg_End > Max_Len - Cm.Frame_Len
              or else Ctx.Seg_Index > Max_Seg_Index
            then
               return;
            end if;
            Begin_Commit (Ctx, Inp, Tab, Out_I);
            Store_Context (W, Ctx, (if Ctx.Phase = Ph_Idle then 0 else Print), Pr);
            Status := Status_OK;
         end Go;
      begin
         if N = 0 then
            Go (Empty_Table);
         else
            declare
               Tab : Dir_Table (0 .. Offset (N) - 1);
               Ok  : Boolean;
            begin
               Read_Table (Dirs, Tab, Ok);
               if Ok then
                  Go (Tab);
               end if;
            end;
         end if;
      end;
      if Status = Status_OK then
         Store_Instr (Ins, Out_I);
      end if;
      return Status;
   end Write_Commit;

   function Write_Close (W : System.Address; P : System.Address; Stopped : C.int; Ins : System.Address) return C.int
   is
      Pr    : Params;
      Ctx   : Context;
      Out_I : Instr;
   begin
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Instr (Ins);
      if W = System.Null_Address
        or else (Stopped /= 0 and then Stopped /= 1)
        or else not Read_Params (P, Pr)
        or else not Idle_Context (W, Pr, Ctx)
      then
         return Status_Bad_Call;
      end if;
      Begin_Close (Ctx, (P => Pr, Commit => Null_Commit), Stopped = 1, Out_I);
      Store_Context (W, Ctx, 0, Pr);
      Store_Instr (Ins, Out_I);
      return Status_OK;
   end Write_Close;

   function Write_Adopt (W : System.Address; P : System.Address; A : System.Address) return C.int is
      Pr  : Params;
      Ctx : Context;
   begin
      if W = System.Null_Address
        or else A = System.Null_Address
        or else not Read_Params (P, Pr)
        or else not Idle_Context (W, Pr, Ctx)
      then
         return Status_Bad_Call;
      end if;
      declare
         In_A : constant C_Adopt_In with Import, Address => A;
         X    : Adopt_In;
      begin
         if In_A.End_Off > Max_Len or else In_A.Has_Records > 1 or else In_A.Version = 0 then
            return Status_Bad_Call;
         end if;
         X :=
           (Gen         => U64 (In_A.Gen),
            Index       => U64 (In_A.Index),
            First       => U64 (In_A.First),
            End_Off     => Offset (In_A.End_Off),
            Version     => U32 (In_A.Version),
            Has_Records => In_A.Has_Records = 1);
         if not Adopt_In_Ok (X) then
            return Status_Bad_Call;
         end if;
         Adopt (Ctx, (P => Pr, Commit => Null_Commit), X);
      end;
      Store_Context (W, Ctx, 0, Pr);
      return Status_OK;
   end Write_Adopt;

   function Write_Adopt_Compacted
     (W : System.Address; P : System.Address; K : System.Address; A : System.Address) return C.int
   is
      Pr  : Params;
      Ctx : Context;
      Kc  : Compact_Order.Compact_Context;
   begin
      if W = System.Null_Address
        or else A = System.Null_Address
        or else not Read_Params (P, Pr)
        or else not Idle_Context (W, Pr, Ctx)
        or else not C_Compact.Read_Context (K, Kc)
        or else not Compact_Order.Adoptable (Kc)
      then
         return Status_Bad_Call;
      end if;
      declare
         In_A : constant C_Adopt_In with Import, Address => A;
         X    : Adopt_In;
      begin
         if In_A.End_Off > Max_Len or else In_A.Has_Records > 1 or else In_A.Version = 0 then
            return Status_Bad_Call;
         end if;
         X :=
           (Gen         => U64 (In_A.Gen),
            Index       => U64 (In_A.Index),
            First       => U64 (In_A.First),
            End_Off     => Offset (In_A.End_Off),
            Version     => U32 (In_A.Version),
            Has_Records => In_A.Has_Records = 1);
         if not Adopt_In_Ok (X)
           or else X.Gen /= Compact_Order.Last_Gen (Kc)
           or else X.Index /= Compact_Order.Last_Index (Kc)
           or else X.First /= Kc.Cfg.First
           or else X.End_Off /= Kc.Seg_End
           or else X.Version /= Pr.Current
         then
            return Status_Bad_Call;
         end if;
         Adopt_Compacted (Ctx, (P => Pr, Commit => Null_Commit), Kc, X);
      end;
      Store_Context (W, Ctx, 0, Pr);
      return Status_OK;
   end Write_Adopt_Compacted;

   function Write_Next
     (W       : System.Address;
      P       : System.Address;
      X       : System.Address;
      Dirs    : System.Address;
      N       : C.size_t;
      Outcome : Unsigned_32;
      Ins     : System.Address)
      return C.int
   is
      Pr     : Params;
      Ctx    : Context;
      Print  : U64;
      Out_I  : Instr;
      Status : C.int := Status_Bad_Call;
   begin
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Instr (Ins);
      if W = System.Null_Address
        or else N > Max_Dirs
        or else (N > 0 and then Dirs = System.Null_Address)
        or else Outcome > 2
        or else not Read_Params (P, Pr)
      then
         return Status_Bad_Call;
      end if;
      declare
         In_W : constant C_Writer with Import, Address => W;
         O    : constant Outcome_Kind := Outcome_Kind'Val (Outcome);
         Cm   : Commit_In := Null_Commit;

         procedure Go (Tab : Dir_Table);

         procedure Go (Tab : Dir_Table) is
            Inp : constant Inputs := (P => Pr, Commit => Cm);
         begin
            if (if Op_Of (Ctx.Phase) = Op_Commit then Print_Of (Cm, Tab) /= Print else Print /= 0)
              or else not Valid_Ctx (Ctx, Inp, Tab)
            then
               return;
            end if;
            Next (Ctx, Inp, Tab, O, Out_I);
            Store_Context (W, Ctx, (if Op_Of (Ctx.Phase) = Op_Commit then Print else 0), Pr);
            Status := Status_OK;
         end Go;
      begin
         if not Of_Words (In_W.W, Pr, Print, Ctx)
           or else Ctx.Phase = Ph_Idle
           or else not Outcome_Ok (Ctx.Phase, O)
         then
            return Status_Bad_Call;
         end if;
         if Op_Of (Ctx.Phase) /= Op_Commit then
            if X /= System.Null_Address or else N /= 0 then
               return Status_Bad_Call;
            end if;
            Go (Empty_Table);
         else
            if not Read_Commit (X, Cm) then
               return Status_Bad_Call;
            end if;
            if N = 0 then
               Go (Empty_Table);
            else
               declare
                  Tab : Dir_Table (0 .. Offset (N) - 1);
                  Ok  : Boolean;
               begin
                  Read_Table (Dirs, Tab, Ok);
                  if Ok then
                     Go (Tab);
                  end if;
               end;
            end if;
         end if;
      end;
      if Status = Status_OK then
         Store_Instr (Ins, Out_I);
      end if;
      return Status;
   end Write_Next;

   ----------------------------------------------------------------------------------------------------------------
   --  A checkpoint: its own context, of 8 words: the phase, the flags, zeros, and the check word.

   Ckpt_Check : constant := Ckpt_Words - 1;
   Ckpt_Used  : constant := 2;
   Ckpt_Seed  : constant U64 := 16#9E37_79B9_7F4A_7C15#;
   Ckpt_Flags : constant := 512;

   procedure To_Ckpt_Words (C : Ckpt_Order.Ckpt_Context; W : out C_Ckpt_Words);

   procedure To_Ckpt_Words (C : Ckpt_Order.Ckpt_Context; W : out C_Ckpt_Words) is
      H : U64 := Ckpt_Seed;
   begin
      W := [others => 0];
      W (0) := Unsigned_64 (Ckpt_Order.Ckpt_Phase'Pos (C.Phase));
      W (1) :=
        Flag (C.Stopped)
        + 2 * Flag (C.Created)
        + 4 * Flag (C.Open)
        + 8 * Flag (C.Tmp_Synced)
        + 16 * Flag (C.Renamed)
        + 32 * Flag (C.Dir_Synced)
        + 64 * Flag (C.Sync_Failed)
        + 128 * Flag (C.Clean_Remove)
        + 256 * Flag (C.Clean_Stop);
      for I in 0 .. Ckpt_Check - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      W (Ckpt_Check) := Unsigned_64 (H);
   end To_Ckpt_Words;

   --  False if a word is out of its range, or the check does not match what was written.
   function Of_Ckpt_Words (W : C_Ckpt_Words; C : out Ckpt_Order.Ckpt_Context) return Boolean;

   function Of_Ckpt_Words (W : C_Ckpt_Words; C : out Ckpt_Order.Ckpt_Context) return Boolean is
      H : U64 := Ckpt_Seed;
   begin
      C := Ckpt_Order.Null_Ckpt;
      for I in 0 .. Ckpt_Check - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      if Unsigned_64 (H) /= W (Ckpt_Check) then
         return False;
      end if;
      for I in Ckpt_Used .. Ckpt_Check - 1 loop
         if W (I) /= 0 then
            return False;
         end if;
      end loop;
      if W (0) > Unsigned_64 (Ckpt_Order.Ckpt_Phase'Pos (Ckpt_Order.Ckpt_Phase'Last)) or else W (1) >= Ckpt_Flags then
         return False;
      end if;
      C.Phase := Ckpt_Order.Ckpt_Phase'Val (W (0));
      C.Stopped := W (1) mod 2 = 1;
      C.Created := (W (1) / 2) mod 2 = 1;
      C.Open := (W (1) / 4) mod 2 = 1;
      C.Tmp_Synced := (W (1) / 8) mod 2 = 1;
      C.Renamed := (W (1) / 16) mod 2 = 1;
      C.Dir_Synced := (W (1) / 32) mod 2 = 1;
      C.Sync_Failed := (W (1) / 64) mod 2 = 1;
      C.Clean_Remove := (W (1) / 128) mod 2 = 1;
      C.Clean_Stop := (W (1) / 256) mod 2 = 1;
      return True;
   end Of_Ckpt_Words;

   procedure Store_Ckpt (A : System.Address; C : Ckpt_Order.Ckpt_Context);

   procedure Store_Ckpt (A : System.Address; C : Ckpt_Order.Ckpt_Context) is
      Out_W : C_Ckpt with Import, Address => A;
      Nw    : C_Ckpt_Words;
   begin
      To_Ckpt_Words (C, Nw);
      Out_W.W := Nw;
   end Store_Ckpt;

   function Ckpt_Begin (W : System.Address; Stopped : C.int; Ins : System.Address) return C.int is
      Ctx   : Ckpt_Order.Ckpt_Context;
      Out_I : Instr;
   begin
      if W /= System.Null_Address then
         declare
            Out_W : C_Ckpt with Import, Address => W;
         begin
            Out_W.W := [others => 0];
         end;
      end if;
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Instr (Ins);
      if W = System.Null_Address or else (Stopped /= 0 and then Stopped /= 1) then
         return Status_Bad_Call;
      end if;
      Ckpt_Order.Begin_Ckpt (Ctx, Stopped = 1, Out_I);
      Store_Ckpt (W, Ctx);
      Store_Instr (Ins, Out_I);
      return Status_OK;
   end Ckpt_Begin;

   function Ckpt_Next (W : System.Address; Outcome : Unsigned_32; Stopped : C.int; Ins : System.Address) return C.int is
      Ctx   : Ckpt_Order.Ckpt_Context;
      Out_I : Instr;
   begin
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      Clear_Instr (Ins);
      if W = System.Null_Address or else Outcome > 2 or else (Stopped /= 0 and then Stopped /= 1) then
         return Status_Bad_Call;
      end if;
      declare
         In_W : constant C_Ckpt with Import, Address => W;
         O    : constant Outcome_Kind := Outcome_Kind'Val (Outcome);
      begin
         if not Of_Ckpt_Words (In_W.W, Ctx)
           or else Ctx.Phase = Ckpt_Order.Ph_K_Idle
           or else not Ckpt_Order.Valid_Ckpt (Ctx)
           or else not Ckpt_Order.Outcome_Ok (Ctx.Phase, O)
         then
            return Status_Bad_Call;
         end if;
         Ckpt_Order.Next_Ckpt (Ctx, O, Stopped = 1, Out_I);
      end;
      Store_Ckpt (W, Ctx);
      Store_Instr (Ins, Out_I);
      return Status_OK;
   end Ckpt_Next;

   function Abi_Size (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 20 =>
            return Unsigned_64 (C_Writer'Size / System.Storage_Unit);

         when 21 =>
            return Unsigned_64 (C_Instr'Size / System.Storage_Unit);

         when 22 =>
            return Unsigned_64 (C_Open_In'Size / System.Storage_Unit);

         when 23 =>
            return Unsigned_64 (C_Commit_In'Size / System.Storage_Unit);

         when 24 =>
            return Unsigned_64 (C_Dir_Entry'Size / System.Storage_Unit);

         when 25 =>
            return Unsigned_64 (C_Adopt_In'Size / System.Storage_Unit);

         when 30 =>
            return Unsigned_64 (C_Ckpt'Size / System.Storage_Unit);

         when 26 =>
            return Unsigned_64 (Instr_Kind'Pos (Instr_Kind'Last) + 1);

         when 27 =>
            return Unsigned_64 (Role_Kind'Pos (Role_Kind'Last) + 1);

         when 28 =>
            return Unsigned_64 (What_Kind'Pos (What_Kind'Last) + 1);

         when 29 =>
            return Unsigned_64 (Point_Kind'Pos (Point_Kind'Last) + 1);

         when others =>
            return 0;
      end case;
   end Abi_Size;
end Core.C_Write;
