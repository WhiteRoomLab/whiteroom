with Interfaces;
with Interfaces.C;
with System;

--  The entry points of the read decisions (Core.Decisions). core.h declares the same names and structs.
package Core.C_API.Decide with SPARK_Mode => Off is
   Context_Words : constant := 48;

   type C_Words is array (0 .. Context_Words - 1) of Unsigned_64 with Convention => C;

   --  What the core keeps between two calls: scalars only, which Go does not look at.
   type C_Decide is record
      W : C_Words;
   end record
   with Convention => C;

   type C_Decide_Event is record
      Kind      : Unsigned_32;
      Head_Read : Unsigned_32;
      Version   : Unsigned_32;
      Typ       : Unsigned_32;
      Crc       : Unsigned_32;
      Ckp       : Unsigned_32;
      Path      : Unsigned_32;
      Reserved  : Unsigned_32;
      Gen       : Unsigned_64;
      Seg       : Unsigned_64;
      Read_To   : Integer_64;
      First_Seq : Unsigned_64;
      Salt      : Unsigned_64;
      Seq       : Unsigned_64;
      Part      : Unsigned_64;
      Ends      : C_Counts;
      Records   : Unsigned_64;
      Remove    : Unsigned_64;
      Pos       : Integer_64;
      Frame_Len : Integer_64;
      Body_Len  : Integer_64;
      Cut       : Integer_64;
      Fail      : C_Failure;
   end record
   with Convention => C;

   function Decide_Begin
     (D    : System.Address;
      P    : System.Address;
      Ck   : System.Address;
      Segs : System.Address;
      N    : C.size_t)
      return C.int
   with Export, Convention => C, External_Name => "wr_decide_begin";

   function Decide_Next
     (D      : System.Address;
      P      : System.Address;
      Ck     : System.Address;
      Segs   : System.Address;
      N      : C.size_t;
      B      : System.Address;
      Len    : C.size_t;
      Absent : C.int;
      Ev     : System.Address;
      Ops    : System.Address;
      Cap    : C.size_t;
      Got    : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_decide_next";

   --  The sizes that wr_abi gives for the codes 14 to 16.
   function Abi_Size (What : Unsigned_32) return Unsigned_64;
end Core.C_API.Decide;
