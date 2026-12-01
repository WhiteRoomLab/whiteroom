with Interfaces;
with Interfaces.C;
with System;

--  The C entry points; core.h declares the same names, structs and codes.
package Core.C_API with SPARK_Mode => Off is
   use Interfaces;
   use type C.int;

   Status_OK       : constant C.int := 0;
   Status_Bad_Call : constant C.int := -1;

   --  The status of the uvarint entry point; the others return the kind of the failure.
   Status_Short : constant C.int := 1;
   Status_Bad   : constant C.int := 2;

   type C_Params is record
      Current  : Unsigned_32;
      Max_Body : Unsigned_32;
   end record
   with Convention => C;

   type C_Quad is array (0 .. 3) of Unsigned_64 with Convention => C;
   type C_Pair is array (0 .. 1) of Unsigned_64 with Convention => C;

   type C_Failure is record
      Kind        : Unsigned_32;
      Code        : Unsigned_32;
      Args        : C_Quad;
      Span_Off    : C_Pair;
      Span_Len    : C_Pair;
      File_Offset : Integer_64;
   end record
   with Convention => C;

   type C_Seg_Header is record
      Gen       : Unsigned_64;
      Index     : Unsigned_64;
      First_Seq : Unsigned_64;
      Salt      : Unsigned_64;
      Version   : Unsigned_32;
      Reserved  : Unsigned_32;
   end record
   with Convention => C;

   type C_Head_Slot is record
      Counter : Unsigned_64;
      Gen     : Unsigned_64;
      Seg     : Unsigned_64;
      End_Off : Unsigned_64;
      Seq     : Unsigned_64;
      Version : Unsigned_32;
      Rec_Crc : Unsigned_32;
   end record
   with Convention => C;

   type C_Ckp_Header is record
      Gen      : Unsigned_64;
      Seq      : Unsigned_64;
      Seg      : Unsigned_64;
      Off      : Unsigned_64;
      Body_Len : Unsigned_64;
      Version  : Unsigned_32;
      Rec_Crc  : Unsigned_32;
      Body_Crc : Unsigned_32;
      Reserved : Unsigned_32;
   end record
   with Convention => C;

   function Crc32c (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_crc32c";

   function Oldest (P : System.Address; Result : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_oldest";

   function Uvarint_Get
     (B : System.Address; N : C.size_t; From : C.size_t; V : System.Address; Len : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_uvarint_get";

   function Uvarint_Put (Result : System.Address; V : Unsigned_64; Len : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_uvarint_put";

   function Seg_Header_Parse
     (B      : System.Address;
      N      : C.size_t;
      P      : System.Address;
      Gen    : Unsigned_64;
      Index  : Unsigned_64;
      H      : System.Address;
      F      : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_seg_header_parse";

   function Seg_Header_Put (Result : System.Address; P : System.Address; H : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_seg_header_put";

   function Head_Slot_Parse
     (B : System.Address; N : C.size_t; P : System.Address; I : Unsigned_32; S : System.Address; F : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_head_slot_parse";

   function Head_Parse
     (B : System.Address; N : C.size_t; P : System.Address; S : System.Address; Older : System.Address;
      F : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_head_parse";

   function Head_Slot_Put (Result : System.Address; P : System.Address; S : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_head_slot_put";

   function Obj_Header_Parse
     (B : System.Address; N : C.size_t; P : System.Address; V : System.Address; F : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_obj_header_parse";

   function Obj_Header_Put (Result : System.Address; P : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_obj_header_put";

   function Ckp_Header_Parse
     (B : System.Address; N : C.size_t; P : System.Address; H : System.Address; F : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckp_header_parse";

   function Ckp_Parse
     (B : System.Address; N : C.size_t; P : System.Address; H : System.Address; F : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckp_parse";

   function Ckp_Header_Put (Result : System.Address; P : System.Address; H : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckp_header_put";

   function Abi (What : Unsigned_32) return Unsigned_64
   with Export, Convention => C, External_Name => "wr_abi";

   function Nop (N : C.size_t) return C.size_t
   with Export, Convention => C, External_Name => "wr_nop";
end Core.C_API;
