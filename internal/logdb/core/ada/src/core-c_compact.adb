with Core.C_API;
with Core.C_Write;
with Core.Failures;
with Core.Write_Model;

package body Core.C_Compact with SPARK_Mode => Off is
   use Core.Compact_Order;
   use Core.Write_Model;
   use type System.Address;
   use type Failures.I64;

   Status_OK       : constant C.int := C_API.Status_OK;
   Status_Bad_Call : constant C.int := C_API.Status_Bad_Call;

   Check_Word : constant := Context_Words - 1;

   --  The words that Go does not look at: a field of the context in each, then the check.
   W_Phase      : constant := 0;
   W_Flags      : constant := 1;
   W_Old_Gen    : constant := 2;
   W_First      : constant := 3;
   W_Limit      : constant := 4;
   W_N_Other    : constant := 5;
   W_Seg        : constant := 6;
   W_Rm_I       : constant := 7;
   W_Obj_N      : constant := 8;
   W_Last_Dir   : constant := 9;   --  Last_Dir + 1
   W_Last_Done  : constant := 10;   --  Last_Done + 1
   W_Dirs_Set   : constant := 11;   --  4 words: the bits 0 .. 63, ..., 192 .. 255 of the set of directories
   W_Cur_Dir    : constant := 15;
   W_Work       : constant := 16;
   W_Seg_N      : constant := 17;
   W_Seg_End    : constant := 18;
   W_Frame_Len  : constant := 19;
   W_Old_N      : constant := 20;
   W_Old_I      : constant := 21;
   W_Ab_I       : constant := 22;
   Flag_Max     : constant := 8192;
   Max_Dir_Word : constant := 256;

   Seed : constant U64 := 16#6C62_272E_07BB_0142#;

   function Mix (H : U64; V : U64) return U64
   is ((H xor V) * 16#0000_0100_0000_01B3#);

   function Flag (B : Boolean) return Unsigned_64
   is (if B then 1 else 0);

   --  Two's complement.
   function Pack_Signed (V : I64) return Unsigned_64;

   function Pack_Signed (V : I64) return Unsigned_64 is
   begin
      if V < 0 then
         return Unsigned_64'Last - Unsigned_64 (-(V + 1));
      end if;
      return Unsigned_64 (V);
   end Pack_Signed;

   function Unpack_Signed (V : Unsigned_64) return I64;

   function Unpack_Signed (V : Unsigned_64) return I64 is
   begin
      if V > Unsigned_64 (I64'Last) then
         return -I64 (Unsigned_64'Last - V) - 1;
      end if;
      return I64 (V);
   end Unpack_Signed;

   function Set_Word (S : Dir_Set; I : Natural) return Unsigned_64;

   function Set_Word (S : Dir_Set; I : Natural) return Unsigned_64 is
      V : Unsigned_64 := 0;
   begin
      for B in 0 .. 63 loop
         if S (Byte (I * 64 + B)) then
            V := V + Shift_Left (Unsigned_64'(1), B);
         end if;
      end loop;
      return V;
   end Set_Word;

   procedure To_Words (C : Compact_Context; W : out C_Words);

   procedure To_Words (C : Compact_Context; W : out C_Words) is
      H : U64 := Seed;
   begin
      W := [others => 0];
      W (W_Phase) := Unsigned_64 (Compact_Phase'Pos (C.Phase));
      W (W_Flags) :=
        Flag (C.Stopped)
        + 2 * Flag (C.Failed)
        + 4 * Flag (C.Work_Synced)
        + 8 * Flag (C.Clean_Remove)
        + 16 * Flag (C.Seg_Synced)
        + 32 * Flag (C.Hdr_Durable)
        + 64 * Flag (C.Name_Durable)
        + 128 * Flag (C.Is_End)
        + 256 * Flag (C.End_Written)
        + 512 * Flag (C.Switched)
        + 1024 * Flag (C.Ckpt_Ok)
        + 2048 * Flag (C.Cfg.Files)
        + 4096 * Flag (C.Cfg.Replace);
      W (W_Old_Gen) := Unsigned_64 (C.Cfg.Old_Gen);
      W (W_First) := Unsigned_64 (C.Cfg.First);
      W (W_Limit) := Pack_Signed (C.Cfg.Limit);
      W (W_N_Other) := Unsigned_64 (C.Cfg.N_Other);
      W (W_Seg) := Unsigned_64 (C.Cfg.Seg);
      W (W_Rm_I) := Unsigned_64 (C.Rm_I);
      W (W_Obj_N) := Unsigned_64 (C.Obj_N);
      W (W_Last_Dir) := Unsigned_64 (C.Last_Dir + 1);
      W (W_Last_Done) := Unsigned_64 (C.Last_Done + 1);
      for I in 0 .. 3 loop
         W (W_Dirs_Set + I) := Set_Word (C.Dirs_Set, I);
      end loop;
      W (W_Cur_Dir) := Unsigned_64 (C.Cur_Dir);
      W (W_Work) := Unsigned_64 (Role_Kind'Pos (C.Work));
      W (W_Seg_N) := Unsigned_64 (C.Seg_N);
      W (W_Seg_End) := Unsigned_64 (C.Seg_End);
      W (W_Frame_Len) := Unsigned_64 (C.Frame_Len);
      W (W_Old_N) := Unsigned_64 (C.Old_N);
      W (W_Old_I) := Unsigned_64 (C.Old_I);
      W (W_Ab_I) := Unsigned_64 (C.Ab_I);
      for I in 0 .. Check_Word - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      W (Check_Word) := Unsigned_64 (H);
   end To_Words;

   --  False if a word is out of its range, or the check does not match what was written. The values that Valid_Compact
   --  judges are not looked at.
   function Of_Words (W : C_Words; C : out Compact_Context) return Boolean;

   function Of_Words (W : C_Words; C : out Compact_Context) return Boolean is
      H : U64 := Seed;
   begin
      C := (others => <>);
      for I in 0 .. Check_Word - 1 loop
         H := Mix (H, U64 (W (I)));
      end loop;
      if Unsigned_64 (H) /= W (Check_Word) then
         return False;
      end if;
      if W (W_Phase) > Unsigned_64 (Compact_Phase'Pos (Compact_Phase'Last))
        or else W (W_Flags) >= Flag_Max
        or else W (W_Last_Dir) > Max_Dir_Word
        or else W (W_Last_Done) > Max_Dir_Word
        or else W (W_Cur_Dir) > 255
        or else W (W_Work) > Unsigned_64 (Role_Kind'Pos (Role_Kind'Last))
        or else W (W_Seg_End) > Max_Len
        or else W (W_Frame_Len) > Max_Frame_Len
      then
         return False;
      end if;
      C.Phase := Compact_Phase'Val (W (W_Phase));
      C.Stopped := W (W_Flags) mod 2 = 1;
      C.Failed := (W (W_Flags) / 2) mod 2 = 1;
      C.Work_Synced := (W (W_Flags) / 4) mod 2 = 1;
      C.Clean_Remove := (W (W_Flags) / 8) mod 2 = 1;
      C.Seg_Synced := (W (W_Flags) / 16) mod 2 = 1;
      C.Hdr_Durable := (W (W_Flags) / 32) mod 2 = 1;
      C.Name_Durable := (W (W_Flags) / 64) mod 2 = 1;
      C.Is_End := (W (W_Flags) / 128) mod 2 = 1;
      C.End_Written := (W (W_Flags) / 256) mod 2 = 1;
      C.Switched := (W (W_Flags) / 512) mod 2 = 1;
      C.Ckpt_Ok := (W (W_Flags) / 1024) mod 2 = 1;
      C.Cfg.Files := (W (W_Flags) / 2048) mod 2 = 1;
      C.Cfg.Replace := (W (W_Flags) / 4096) mod 2 = 1;
      C.Cfg.Old_Gen := U64 (W (W_Old_Gen));
      C.Cfg.First := U64 (W (W_First));
      C.Cfg.Limit := Unpack_Signed (W (W_Limit));
      C.Cfg.N_Other := U64 (W (W_N_Other));
      C.Cfg.Seg := U64 (W (W_Seg));
      C.Rm_I := U64 (W (W_Rm_I));
      C.Obj_N := U64 (W (W_Obj_N));
      C.Last_Dir := Integer (W (W_Last_Dir)) - 1;
      C.Last_Done := Integer (W (W_Last_Done)) - 1;
      for I in 0 .. 3 loop
         for B in 0 .. 63 loop
            C.Dirs_Set (Byte (I * 64 + B)) := (W (W_Dirs_Set + I) / Shift_Left (Unsigned_64'(1), B)) mod 2 = 1;
         end loop;
      end loop;
      C.Cur_Dir := Byte (W (W_Cur_Dir));
      C.Work := Role_Kind'Val (W (W_Work));
      C.Seg_N := U64 (W (W_Seg_N));
      C.Seg_End := Offset (W (W_Seg_End));
      C.Frame_Len := Offset (W (W_Frame_Len));
      C.Old_N := U64 (W (W_Old_N));
      C.Old_I := U64 (W (W_Old_I));
      C.Ab_I := U64 (W (W_Ab_I));
      return True;
   end Of_Words;

   procedure Store_Context (A : System.Address; C : Compact_Context);

   procedure Store_Context (A : System.Address; C : Compact_Context) is
      Out_W : C_Compact with Import, Address => A;
      Nw    : C_Words;
   begin
      To_Words (C, Nw);
      Out_W.W := Nw;
   end Store_Context;

   function Read_Context (W : System.Address; K : out Compact_Context) return Boolean is
   begin
      K := (others => <>);
      if W = System.Null_Address then
         return False;
      end if;
      declare
         In_W : constant C_Compact with Import, Address => W;
      begin
         return Of_Words (In_W.W, K) and then Valid_Compact (K);
      end;
   end Read_Context;

   --  The input of a compaction, read from Go's memory. False if a number is out of its range.
   function Read_In (A : System.Address; X : out Compact_In) return Boolean;

   function Read_In (A : System.Address; X : out Compact_In) return Boolean is
   begin
      X := Null_In;
      if A = System.Null_Address then
         return False;
      end if;
      declare
         In_X : constant C_Compact_In with Import, Address => A;
      begin
         if In_X.Files > 1
           or else In_X.Replace > 1
           or else In_X.N_Other > Unsigned_64 (Max_Count)
           or else In_X.Old_Gen > Unsigned_64 (Max_Seg_Index)
           or else In_X.Seg > Unsigned_64 (Max_Seg_Index)
         then
            return False;
         end if;
         X :=
           (Old_Gen => U64 (In_X.Old_Gen),
            First   => U64 (In_X.First),
            Limit   => I64 (In_X.Limit),
            N_Other => U64 (In_X.N_Other),
            Files   => In_X.Files = 1,
            Replace => In_X.Replace = 1,
            Seg     => U64 (In_X.Seg));
      end;
      return In_Ok (X);
   end Read_In;

   --  The item that Go offers, read from Go's memory: every number is in its range, and a field that the kind does not
   --  use is zero. False if not.
   function Read_Offer (A : System.Address; X : out Offer_Item) return Boolean;

   function Read_Offer (A : System.Address; X : out Offer_Item) return Boolean is
   begin
      X := (Kind => Of_Abort, Dir => 0, Rewrite => False, Len => 0);
      if A = System.Null_Address then
         return False;
      end if;
      declare
         In_X : constant C_Offer with Import, Address => A;
      begin
         if In_X.Kind > Unsigned_32 (Offer_Kind'Pos (Offer_Kind'Last))
           or else In_X.Dir > 255
           or else In_X.Rewrite > 1
           or else In_X.Reserved /= 0
           or else In_X.Len > Unsigned_64 (Max_Len)
         then
            return False;
         end if;
         X :=
           (Kind    => Offer_Kind'Val (In_X.Kind),
            Dir     => Byte (In_X.Dir),
            Rewrite => In_X.Rewrite = 1,
            Len     => Offset (In_X.Len));
      end;
      return
        (X.Dir = 0 or else X.Kind in Of_Object | Of_Dir)
        and then (not X.Rewrite or else X.Kind = Of_Object)
        and then (X.Len = 0 or else X.Kind in Of_Frame | Of_End_Frame | Of_Old);
   end Read_Offer;

   function Compact_Begin (W : System.Address; X : System.Address; Ins : System.Address) return C.int is
      Ctx   : Compact_Context;
      Inp   : Compact_In;
      Out_I : Instr;
   begin
      if W /= System.Null_Address then
         declare
            Out_W : C_Compact with Import, Address => W;
         begin
            Out_W.W := [others => 0];
         end;
      end if;
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      C_Write.Clear_Instr (Ins);
      if W = System.Null_Address or else not Read_In (X, Inp) then
         return Status_Bad_Call;
      end if;
      Begin_Compact (Ctx, Inp, Out_I);
      Store_Context (W, Ctx);
      C_Write.Store_Instr (Ins, Out_I);
      return Status_OK;
   end Compact_Begin;

   function Compact_Next (W : System.Address; Outcome : Unsigned_32; Ins : System.Address) return C.int is
      Ctx   : Compact_Context;
      Out_I : Instr;
   begin
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      C_Write.Clear_Instr (Ins);
      if Outcome > 2 or else not Read_Context (W, Ctx) or else Ctx.Phase = Ph_Idle then
         return Status_Bad_Call;
      end if;
      if not Outcome_Ok (Ctx.Phase, Outcome_Kind'Val (Outcome)) then
         return Status_Bad_Call;
      end if;
      Next (Ctx, Outcome_Kind'Val (Outcome), Out_I);
      Store_Context (W, Ctx);
      C_Write.Store_Instr (Ins, Out_I);
      return Status_OK;
   end Compact_Next;

   function Compact_Offer (W : System.Address; X : System.Address; Ins : System.Address) return C.int is
      Ctx   : Compact_Context;
      Item  : Offer_Item;
      Out_I : Instr;
   begin
      if Ins = System.Null_Address then
         return Status_Bad_Call;
      end if;
      C_Write.Clear_Instr (Ins);
      if not Read_Context (W, Ctx)
        or else not Is_Want (Ctx.Phase)
        or else not Read_Offer (X, Item)
        or else not Offer_Ok (Ctx, Item)
      then
         return Status_Bad_Call;
      end if;
      Offer (Ctx, Item, Out_I);
      Store_Context (W, Ctx);
      C_Write.Store_Instr (Ins, Out_I);
      return Status_OK;
   end Compact_Offer;

   function Abi_Size (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 31 =>
            return Unsigned_64 (C_Compact'Size / System.Storage_Unit);

         when 32 =>
            return Unsigned_64 (C_Compact_In'Size / System.Storage_Unit);

         when 33 =>
            return Unsigned_64 (C_Offer'Size / System.Storage_Unit);

         when others =>
            return 0;
      end case;
   end Abi_Size;
end Core.C_Compact;
