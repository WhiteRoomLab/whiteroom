with Core.Crc;

package body Core.C_API with SPARK_Mode => Off is
   use type C.size_t;
   use type System.Address;

   --  Go lengths fit, but the core refuses what the proof does not cover.
   Max_N : constant := Offset'Last - 1;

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
      begin
         Out_V := 0;
         if P = System.Null_Address then
            return Status_Bad_Call;
         end if;
         declare
            In_P : constant C_Params with Import, Address => P;
            V    : constant Params := (Current => U32 (In_P.Current), Max_Body => U32 (In_P.Max_Body));
         begin
            if not Valid (V) then
               return Status_Bad_Call;
            end if;
            Out_V := Core.Oldest (V);
            return Status_OK;
         end;
      end;
   end Oldest;

   function Abi (What : Unsigned_32) return Unsigned_64 is
   begin
      case What is
         when 1 =>
            return Unsigned_64 (C_Params'Size / System.Storage_Unit);
         when others =>
            return 0;
      end case;
   end Abi;

   function Nop (N : C.size_t) return C.size_t
   is (N + 1);
end Core.C_API;
