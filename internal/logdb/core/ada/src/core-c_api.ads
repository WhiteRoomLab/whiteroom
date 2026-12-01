with Interfaces;
with Interfaces.C;
with System;

--  The C entry points; core.h declares the same names, structs and codes.
package Core.C_API with SPARK_Mode => Off is
   use Interfaces;
   use type C.int;

   Status_OK       : constant C.int := 0;
   Status_Bad_Call : constant C.int := -1;

   type C_Params is record
      Current  : Unsigned_32;
      Max_Body : Unsigned_32;
   end record
   with Convention => C;

   function Crc32c (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_crc32c";

   function Oldest (P : System.Address; Result : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_oldest";

   function Abi (What : Unsigned_32) return Unsigned_64
   with Export, Convention => C, External_Name => "wr_abi";

   function Nop (N : C.size_t) return C.size_t
   with Export, Convention => C, External_Name => "wr_nop";
end Core.C_API;
