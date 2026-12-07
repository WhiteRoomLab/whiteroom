with Core.Records;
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


   --  The descriptor of an op: wr_op in core.h, and what Core.Records.Parse_Ops writes.
   subtype C_Op is Records.Desc;

   type C_Counts is record
      Parts      : Unsigned_64;
      Keys       : Unsigned_64;
      Objects    : Unsigned_64;
      Events     : Unsigned_64;
      Next_Event : Unsigned_64;
   end record
   with Convention => C;

   type C_Body_Info is record
      Seq        : Unsigned_64;
      Part       : Unsigned_64;
      Counts     : C_Counts;
      Op_Count   : Unsigned_64;
      Ops_First  : Unsigned_64;
      Typ        : Unsigned_32;
      Reserved   : Unsigned_32;
   end record
   with Convention => C;

   type C_Ops_Cursor is record
      Pos   : Unsigned_64;
      Left  : Unsigned_64;
      Len   : Unsigned_64;
      Check : Unsigned_64;
   end record
   with Convention => C;


   type C_Ckp_Head is record
      Next_Event : Unsigned_64;
      Events     : Unsigned_64;
      Tables     : Unsigned_64;
   end record
   with Convention => C;

   type C_Ckp_Cursor is record
      Pos           : Unsigned_64;
      Tables_Left   : Unsigned_64;
      Keys_Left     : Unsigned_64;
      Objects_Left  : Unsigned_64;
      Prev_Table    : Unsigned_64;
      Prev_Key_Off  : Unsigned_64;
      Prev_Key_Len  : Unsigned_64;
      Viol_Key_Off  : Unsigned_64;
      Viol_Key_Len  : Unsigned_64;
      Viol_Prev_Off : Unsigned_64;
      Viol_Prev_Len : Unsigned_64;
      Prev_Hash_Off : Unsigned_64;
      Next_Event    : Unsigned_64;
      Events        : Unsigned_64;
      Len           : Unsigned_64;
      Check         : Unsigned_64;
      Section       : Unsigned_32;
      Has_Prev_Key  : Unsigned_32;
      Viol          : Unsigned_32;
      Has_Prev_Hash : Unsigned_32;
   end record
   with Convention => C;

   type C_Ckp_Item is record
      Id        : Unsigned_64;
      Count     : Unsigned_64;
      Key_Off   : Unsigned_64;
      Key_Len   : Unsigned_64;
      Val_Off   : Unsigned_64;
      Val_Len   : Unsigned_64;
      Hash_Off  : Unsigned_64;
      Seg       : Unsigned_64;
      Off       : Unsigned_64;
      Size      : Unsigned_64;
      Kind      : Unsigned_32;
      Placement : Unsigned_32;
   end record
   with Convention => C;

   function Crc32c (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_crc32c";

   --  Crc32c in software only (slicing-by-8): the tests of the two ways.
   function Crc32c_Soft (P : System.Address; N : C.size_t; Init : Unsigned_32; Result : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_crc32c_soft";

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


   function Frame_Parse
     (B         : System.Address;
      N         : C.size_t;
      Salt      : Unsigned_64;
      P         : System.Address;
      Body_Len  : System.Address;
      Frame_Len : System.Address;
      Crc       : System.Address;
      F         : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_frame_parse";

   function Frame_Put
     (Result  : System.Address;
      Cap     : C.size_t;
      Salt    : Unsigned_64;
      Payload : System.Address;
      Len     : C.size_t;
      P       : System.Address;
      Written : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_frame_put";

   function Body_Parse (B : System.Address; N : C.size_t; Info : System.Address; F : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_body_parse";

   function Ops_Begin
     (B : System.Address; N : C.size_t; Cursor : System.Address; Info : System.Address; F : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_ops_begin";

   function Ops_Next
     (B      : System.Address;
      N      : C.size_t;
      Cursor : System.Address;
      Ops    : System.Address;
      Cap    : C.size_t;
      Got    : System.Address;
      F      : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_ops_next";

   function Body_Put_Start
     (Result : System.Address; Cap : C.size_t; Typ : Unsigned_32; Seq : Unsigned_64; Written : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_body_put_start";

   function Base_End_Put
     (Result : System.Address; Cap : C.size_t; E : System.Address; Written : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_base_end_put";

   function Op_Size (O : System.Address; Size : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_op_size";

   function Op_Put
     (Result  : System.Address;
      Cap     : C.size_t;
      O       : System.Address;
      Key     : System.Address;
      Klen    : C.size_t;
      Value   : System.Address;
      Vlen    : C.size_t;
      Hash    : System.Address;
      Hlen    : C.size_t;
      Written : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_op_put";


   function Ckp_Begin
     (B : System.Address; N : C.size_t; Cursor : System.Address; H : System.Address; F : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckp_begin";

   function Ckp_Next
     (B       : System.Address;
      N       : C.size_t;
      Seg_Max : Unsigned_64;
      P       : System.Address;
      Cursor  : System.Address;
      Items   : System.Address;
      Cap     : C.size_t;
      Got     : System.Address;
      Done    : System.Address;
      F       : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_ckp_next";

   function Ckp_Head_Put
     (Result : System.Address; Cap : C.size_t; H : System.Address; Written : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_ckp_head_put";

   function Ckp_Table_Put
     (Result : System.Address; Cap : C.size_t; Id : Unsigned_32; Count : Unsigned_64; Written : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_ckp_table_put";

   function Ckp_Entry_Put
     (Result  : System.Address;
      Cap     : C.size_t;
      Key     : System.Address;
      Klen    : C.size_t;
      Value   : System.Address;
      Vlen    : C.size_t;
      Written : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_ckp_entry_put";

   function Ckp_Object_Put
     (Result    : System.Address;
      Cap       : C.size_t;
      Hash      : System.Address;
      Hlen      : C.size_t;
      Placement : Unsigned_32;
      Seg       : Unsigned_64;
      Off       : Unsigned_64;
      Size      : Unsigned_64;
      Written   : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_ckp_object_put";

   function Abi (What : Unsigned_32) return Unsigned_64
   with Export, Convention => C, External_Name => "wr_abi";

   function Nop (N : C.size_t) return C.size_t
   with Export, Convention => C, External_Name => "wr_nop";

private
   --  Cap is limited so that the array of descriptors is a size that a caller can have, and Parse_Ops takes it.
   Max_Batch : constant := Records.Max_Descs;

   --  The two stretches share a byte (Core.C_API.Decide uses it too).
   function Overlap (A : System.Address; AL : C.size_t; B : System.Address; BL : C.size_t) return Boolean;
end Core.C_API;
