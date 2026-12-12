with Ada.Unchecked_Conversion;
with Core.C_API.Compact;
with Core.C_API.Decide;
with Core.C_API.Formats;
with Core.C_API.Salvage;
with Core.C_API.Write;
with Core.Failures;

package body Core.C_API with SPARK_Mode => Off is
   use Core.Write_Model;
   use type C.size_t;

   function To_Num is new Ada.Unchecked_Conversion (System.Address, Unsigned_64);

   --  The two stretches share a byte. Both are well inside the address space, so nothing wraps.
   function Overlap (A : System.Address; AL : C.size_t; B : System.Address; BL : C.size_t) return Boolean
   is (AL > 0
       and then BL > 0
       and then To_Num (A) < To_Num (B) + Unsigned_64 (BL)
       and then To_Num (B) < To_Num (A) + Unsigned_64 (AL));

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

   function Flag32 (B : Boolean) return Unsigned_32
   is (if B then 1 else 0);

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

   function Abi (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 1 =>
            return Unsigned_64 (C_Params'Size / System.Storage_Unit);

         when 2 =>
            return Unsigned_64 (C_Failure'Size / System.Storage_Unit);

         when 5 =>
            return Unsigned_64 (C_Ckp_Header'Size / System.Storage_Unit);

         when 6 =>
            return Unsigned_64 (Failures.Reason'Pos (Failures.Reason'Last) + 1);

         when 7 =>
            return Unsigned_64 (C_Op'Size / System.Storage_Unit);

         when 10 =>
            return Unsigned_64 (C_Counts'Size / System.Storage_Unit);

         when 3 | 4 | 8 | 9 | 11 .. 13 =>
            return Formats.Abi_Size (What);

         when 14 .. 16 =>
            return Decide.Abi_Size (What);

         when 17 .. 19 =>
            return Salvage.Abi_Size (What);

         when 20 .. 30 =>
            return Write.Abi_Size (What);

         when 31 .. 33 =>
            return Compact.Abi_Size (What);

         when others =>
            return 0;
      end case;
   end Abi;

   function Nop (N : C.size_t) return C.size_t
   is (N + 1);
end Core.C_API;
