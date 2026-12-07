with Interfaces;
with Interfaces.C;
with System;
with Core.Compact_Order;

--  The C entry points of the write order of a compaction (Core.Compact_Order); core.h declares the same names, structs
--  and codes.
package Core.C_Compact with SPARK_Mode => Off is
   use Interfaces;

   Context_Words : constant := 24;

   type C_Words is array (0 .. Context_Words - 1) of Unsigned_64 with Convention => C;

   --  What the core keeps of a compaction between two calls: scalars only, which Go does not look at.
   type C_Compact is record
      W : C_Words;
   end record
   with Convention => C;

   type C_Compact_In is record
      Old_Gen  : Unsigned_64;
      First    : Unsigned_64;
      Limit    : Integer_64;
      N_Other  : Unsigned_64;
      Seg      : Unsigned_64;
      Files    : Unsigned_32;
      Replace  : Unsigned_32;
   end record
   with Convention => C;

   type C_Offer is record
      Kind     : Unsigned_32;
      Dir      : Unsigned_32;
      Rewrite  : Unsigned_32;
      Reserved : Unsigned_32;
      Len      : Unsigned_64;
   end record
   with Convention => C;

   function Compact_Begin (W : System.Address; X : System.Address; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_compact_begin";

   function Compact_Next (W : System.Address; Outcome : Unsigned_32; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_compact_next";

   function Compact_Offer (W : System.Address; X : System.Address; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_compact_offer";

   --  The context that Go holds, which the core wrote (the check word, every word in its range) and which is valid.
   --  It may be at its end: Core.C_Write asks for it when it adopts the segment that a compaction has left.
   function Read_Context (W : System.Address; K : out Compact_Order.Compact_Context) return Boolean;

   --  The sizes that wr_abi gives for the codes 31 to 33.
   function Abi_Size (What : Unsigned_32) return Unsigned_64;
end Core.C_Compact;
