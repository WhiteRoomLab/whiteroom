with Core.Records;
with Core.Write_Model;
with Interfaces;
with Interfaces.C;
with System;

--  The types, the checks and wr_abi that the C entry points share; the children (Decide, Formats, Salvage, Write,
--  Compact) hold the entry points. core.h declares the same names, structs and codes.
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

   function Abi (What : Unsigned_32) return Unsigned_64
   with Export, Convention => C, External_Name => "wr_abi";

   function Nop (N : C.size_t) return C.size_t
   with Export, Convention => C, External_Name => "wr_nop";

private
   --  Cap is limited so that the array of descriptors is a size that a caller can have, and Parse_Ops takes it.
   Max_Batch : constant := Records.Max_Descs;

   --  The two stretches share a byte (the children use it).
   function Overlap (A : System.Address; AL : C.size_t; B : System.Address; BL : C.size_t) return Boolean;

   --  What the entry points use: an instruction goes to Go's memory, or zeros go there.
   procedure Store_Instr (A : System.Address; X : Core.Write_Model.Instr);

   procedure Clear_Instr (A : System.Address);
end Core.C_API;
