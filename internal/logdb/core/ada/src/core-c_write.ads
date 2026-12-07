with Interfaces;
with Interfaces.C;
with System;
with Core.Write_Model;

--  The C entry points of the write order (Core.Write_Order); core.h declares the same names, structs and codes.
package Core.C_Write with SPARK_Mode => Off is
   use Interfaces;

   Context_Words : constant := 64;

   type C_Words is array (0 .. Context_Words - 1) of Unsigned_64 with Convention => C;

   --  What the core keeps between two calls: scalars only, which Go does not look at.
   type C_Writer is record
      W : C_Words;
   end record
   with Convention => C;

   Ckpt_Words : constant := 8;

   type C_Ckpt_Words is array (0 .. Ckpt_Words - 1) of Unsigned_64 with Convention => C;

   --  What the core keeps of a checkpoint between two calls: scalars only, which Go does not look at.
   type C_Ckpt is record
      W : C_Ckpt_Words;
   end record
   with Convention => C;

   type C_Instr is record
      Kind   : Unsigned_32;
      Role   : Unsigned_32;
      What   : Unsigned_32;
      Point  : Unsigned_32;
      Ignore : Unsigned_32;
      Count  : Unsigned_32;
      Index  : Unsigned_64;
      Gen    : Unsigned_64;
      Seg    : Unsigned_64;
      First  : Unsigned_64;
      Off    : Integer_64;
      Size   : Integer_64;
   end record
   with Convention => C;

   type C_Open_In is record
      Gen         : Unsigned_64;
      Index       : Unsigned_64;
      First       : Unsigned_64;
      End_Off     : Unsigned_64;
      Cut         : Integer_64;
      Torn        : Unsigned_64;
      Version     : Unsigned_32;
      Has_Records : Unsigned_32;
   end record
   with Convention => C;

   type C_Commit_In is record
      N         : Unsigned_64;
      Frame_Len : Unsigned_64;
      Seq       : Unsigned_64;
      Limit     : Integer_64;
      Stopped   : Unsigned_32;
      Reserved  : Unsigned_32;
   end record
   with Convention => C;

   type C_Dir_Entry is record
      First    : Unsigned_64;
      Dir      : Unsigned_32;
      Reserved : Unsigned_32;
   end record
   with Convention => C;

   type C_Adopt_In is record
      Gen         : Unsigned_64;
      Index       : Unsigned_64;
      First       : Unsigned_64;
      End_Off     : Unsigned_64;
      Version     : Unsigned_32;
      Has_Records : Unsigned_32;
   end record
   with Convention => C;

   function Write_Open (W : System.Address; P : System.Address; O : System.Address; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_write_open";

   function Write_Commit
     (W    : System.Address;
      P    : System.Address;
      X    : System.Address;
      Dirs : System.Address;
      N    : C.size_t;
      Ins  : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_write_commit";

   function Write_Close (W : System.Address; P : System.Address; Stopped : C.int; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_write_close";

   function Write_Adopt (W : System.Address; P : System.Address; A : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_write_adopt";

   function Write_Adopt_Compacted
     (W : System.Address; P : System.Address; K : System.Address; A : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_write_adopt_compacted";

   function Write_Next
     (W       : System.Address;
      P       : System.Address;
      X       : System.Address;
      Dirs    : System.Address;
      N       : C.size_t;
      Outcome : Unsigned_32;
      Ins     : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_write_next";

   function Ckpt_Begin (W : System.Address; Stopped : C.int; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckpt_begin";

   function Ckpt_Next (W : System.Address; Outcome : Unsigned_32; Stopped : C.int; Ins : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckpt_next";

   --  What the other C entry points use: an instruction goes to Go's memory, or zeros go there.
   procedure Store_Instr (A : System.Address; X : Core.Write_Model.Instr);

   procedure Clear_Instr (A : System.Address);

   --  The sizes that wr_abi gives for the codes 20 to 25 and 30, and the numbers of the kinds, roles, writes and
   --  points for the codes 26 to 29.
   function Abi_Size (What : Unsigned_32) return Unsigned_64;
end Core.C_Write;
