package Core.Failures with SPARK_Mode, Pure is
   --  What a decoder reports when it refuses its input: codes and numbers only. Go makes the text, and the error
   --  (CorruptError or VersionError), from them.

   type Failure_Kind is (Ok, Corrupt, Version, Bad_Call);

   --  Later phases append; the C codes are the positions, so never reorder. Args holds the numbers of the text:
   --    Bad_Format_Version, Unknown_Envelope: the number; Bad_Header_Size: the size; Wrong_Names: the generation and
   --    the index; Bad_File_Size: the length and the wanted length.
   --  A Version failure has the unread version in Args (1).
   type Reason is
     (None,
      Short_File,
      Not_Segment,
      Not_Head,
      Not_Object,
      Not_Checkpoint,
      Bad_Format_Version,
      Bad_Header_CRC,
      Bad_Slot_CRC,
      Bad_Header_Size,
      Nonzero_Reserved,
      Wrong_Names,
      Bad_Slot_Fields,
      Bad_File_Size,
      No_Valid_Slot,
      Bad_Header_Fields,
      Bad_Body_CRC,
      Sealed_Envelope,
      Unknown_Envelope);

   type Args_Array is array (1 .. 4) of U64;
   type Span_Array is array (1 .. 2) of Offset;

   type I64 is range -2**63 .. 2**63 - 1;

   --  File_Offset is the offset of the damage in a segment, or -1 for the whole file; the spans are for the decoders
   --  that name stretches of a buffer.
   type Failure is record
      Kind        : Failure_Kind := Ok;
      Code        : Reason := None;
      Args        : Args_Array := [others => 0];
      Span_Off    : Span_Array := [others => 0];
      Span_Len    : Span_Array := [others => 0];
      File_Offset : I64 := -1;
   end record;

   No_Failure : constant Failure :=
     (Kind        => Ok,
      Code        => None,
      Args        => [0, 0, 0, 0],
      Span_Off    => [0, 0],
      Span_Len    => [0, 0],
      File_Offset => -1);

   function Corruption (Why : Reason; A1 : U64 := 0; A2 : U64 := 0) return Failure
   is (Failure'(Kind => Corrupt, Code => Why, Args => [A1, A2, 0, 0], others => <>));

   function Unread_Version (V : U32) return Failure
   is (Failure'(Kind => Version, Args => [U64 (V), 0, 0, 0], others => <>));
end Core.Failures;
