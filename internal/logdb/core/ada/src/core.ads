package Core with SPARK_Mode, Pure is
   type Byte is mod 2**8;
   type U32 is mod 2**32;
   type U64 is mod 2**64;

   --  Go lengths always fit, and the bound leaves room for I + 8 without overflow.
   type Offset is range 0 .. 2**62 with Size => 64;
   type Bytes is array (Offset range <>) of Byte;

   Max_Body_Limit : constant := 2**28;

   --  The largest buffer that a decoder of variable-length formats looks at (2^60 bytes, far above what Go can hold),
   --  which keeps every length and every sum of lengths and sizes inside Offset.
   Max_Len : constant := 2**60;

   --  What Go passes with every call: the program's format version and its bound of a record body (Go's maxBody).
   type Params is record
      Current  : U32;
      Max_Body : U32;
   end record;

   function Valid (P : Params) return Boolean
   is (P.Current >= 1 and then P.Max_Body >= 9 and then P.Max_Body <= Max_Body_Limit);

   --  The oldest format version the program still reads (docs 3.5, the window of two versions).
   function Oldest (P : Params) return U32
   is (if P.Current > 1 then P.Current - 1 else 1)
   with Pre => Valid (P), Post => Oldest'Result >= 1 and then Oldest'Result <= P.Current;
end Core;
