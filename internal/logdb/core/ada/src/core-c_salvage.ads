with Interfaces;
with Interfaces.C;
with System;
with Core.C_API;

--  The C entry points of the salvage scan (docs 3.6); core.h declares the same names, structs and codes.
package Core.C_Salvage with SPARK_Mode => Off is
   use Interfaces;

   --  The first word of a context that wr_salvage_begin made.
   Context_Tag : constant Unsigned_64 := 16#7773_6C76_5F63_7478#;

   --  The context of the scan of a generation: scalars, which the caller keeps and does not change.
   type C_Salvage is record
      Tag      : Unsigned_64;
      Gen      : Unsigned_64;
      Seq      : Unsigned_64;
      Part     : Unsigned_64;
      Ck_Seq   : Unsigned_64;
      Last_Ev  : Unsigned_64;
      Salt     : Unsigned_64;
      Pos      : Unsigned_64;
      Len      : Unsigned_64;
      Check    : Unsigned_64;
      Base     : Unsigned_32;
      Use_Ck   : Unsigned_32;
      Last     : Unsigned_32;
      Reserved : Unsigned_32;
   end record
   with Convention => C;

   type C_Salvage_Segment is record
      Salt      : Unsigned_64;
      First_Seq : Unsigned_64;
      Q_Seq     : Unsigned_64;
      Decision  : Unsigned_32;
      Reserved  : Unsigned_32;
      Why       : C_API.C_Failure;
   end record
   with Convention => C;

   type C_Salvage_Event is record
      Off        : Unsigned_64;
      Len        : Unsigned_64;
      Pad        : Unsigned_64;
      Seq        : Unsigned_64;
      Part       : Unsigned_64;
      Counts     : C_API.C_Counts;
      Op_Count   : Unsigned_64;
      Lost_First : Unsigned_64;
      Lost_Last  : Unsigned_64;
      Ev_Lo      : Unsigned_64;
      Ev_Hi      : Unsigned_64;
      Q_Seq      : Unsigned_64;
      Q_Part     : Unsigned_64;
      Last_Ev    : Unsigned_64;
      Body_Len   : Unsigned_32;
      Crc        : Unsigned_32;
      Kind       : Unsigned_32;
      Typ        : Unsigned_32;
      Lost       : Unsigned_32;
      Was_Base   : Unsigned_32;
      Q_Base     : Unsigned_32;
      Reserved   : Unsigned_32;
      Why        : C_API.C_Failure;
   end record
   with Convention => C;

   function Salvage_Begin (Ctx : System.Address; Gen : Unsigned_64; Use_Ck : Unsigned_32; Ck_Seq : Unsigned_64)
      return C.int
   with Export, Convention => C, External_Name => "wr_salvage_begin";

   function Salvage_Fit
     (Present   : Unsigned_32;
      B         : System.Address;
      N         : C.size_t;
      P         : System.Address;
      Ck        : System.Address;
      Use_Ck    : System.Address;
      Frame_Len : System.Address;
      F         : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_salvage_fit";

   function Salvage_Segment
     (Ctx   : System.Address;
      B     : System.Address;
      N     : C.size_t;
      P     : System.Address;
      Index : Unsigned_64;
      Last  : Unsigned_32;
      Seg   : System.Address)
      return C.int
   with Export, Convention => C, External_Name => "wr_salvage_segment";

   function Salvage_Next
     (Ctx : System.Address; B : System.Address; N : C.size_t; P : System.Address; Ev : System.Address) return C.int
   with Export, Convention => C, External_Name => "wr_salvage_next";

   --  The sizes that wr_abi gives for the codes 17 to 19.
   function Abi_Size (What : Unsigned_32) return Unsigned_64;
end Core.C_Salvage;
