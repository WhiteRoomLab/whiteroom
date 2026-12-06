with Interfaces.C;
with System;

package body Core.Crc.Hw with SPARK_Mode => Off is
   function Crc32c_Hw
     (Init : Interfaces.Unsigned_32; P : System.Address; N : Interfaces.C.size_t; Result : System.Address)
      return Interfaces.C.int
   with Import, Convention => C, External_Name => "wr_crc32c_hw";

   procedure Try (C : U32; B : Bytes; Done : out Boolean; R : out U32) is
      use type Interfaces.C.int;
      Out_V : U32 := 0;
   begin
      Done := False;
      R := 0;
      if B'Length > 0
        and then Crc32c_Hw
                   (Interfaces.Unsigned_32 (C), B'Address, Interfaces.C.size_t (B'Length), Out_V'Address) = 1
      then
         Done := True;
         R := Out_V;
      end if;
   end Try;
end Core.Crc.Hw;
