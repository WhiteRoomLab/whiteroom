package Core.Failures with SPARK_Mode, Pure is
   --  What a decoder reports when it refuses its input: codes and numbers only. Go makes the text, and the error
   --  (CorruptError or VersionError), from them.

   type Failure_Kind is (Ok, Corrupt, Version, Bad_Call);

   --  Later phases append; the C codes are the positions, so never reorder. Args holds the numbers of the text:
   --    Bad_Format_Version, Unknown_Envelope, Bad_Record_Length, Unknown_Record_Type, Invalid_Table, Key_Too_Long,
   --    Bad_Object_Size, Unknown_Op, Table_No_Keys, Unknown_Placement: the number; Bad_Header_Size: the size;
   --    Wrong_Names: the generation and the index; Bad_File_Size: the length and the wanted length;
   --    Tables_Out_Of_Order: the table and the one before; Bad_Event_Counts: the events and the next event.
   --  Keys_Out_Of_Order names the two keys by Span_Off and Span_Len (1 and 2), Object_Out_Of_Order and
   --  Bad_Object_Location the hash by Span_Off (1) and Span_Len (1).
   --  The reasons of the read decisions (Core.Decisions): Names_Incomplete: the generation; Missing_Segment: the index
   --  and the generation; Not_In_Log: the sequence number, the generation, the segment and the offset; Record_Follows:
   --  the offset; Bad_First_Seq: the header's number and the wanted one; Seq_Mismatch and Part_Mismatch: the number
   --  found and the wanted one; Base_End_Mismatch: the generation. The salvage scan (Core.Salvage) uses Seq_Mismatch to
   --  Base_After_End too, and Event_Number: the number and the least one wanted; Event_Sequence_Exact and
   --  Event_Sequence_Range: the sequence number of the event and that of its record.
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
      Unknown_Envelope,
      Truncated_Record,
      Bad_Record_Length,
      Bad_Record_CRC,
      Nonzero_Padding,
      Truncated_Body,
      Unknown_Record_Type,
      Bad_Uvarint,
      Trailing_Bytes,
      Truncated_Op,
      Invalid_Table,
      Key_Too_Long,
      Bad_Object_Size,
      Unknown_Op,
      Tables_Out_Of_Order,
      Table_No_Keys,
      Keys_Out_Of_Order,
      Object_Out_Of_Order,
      Bad_Object_Location,
      Unknown_Placement,
      Bad_Event_Counts,
      Names_Incomplete,
      Head_Mismatch,
      Missing_Segment,
      No_Complete_Generation,
      Not_In_Log,
      Record_Follows,
      No_Records,
      Bad_First_Seq,
      Commit_In_Base,
      Seq_Mismatch,
      Part_Mismatch,
      Base_End_Mismatch,
      Base_In_Gen_1,
      Base_After_End,
      Event_Number,
      Event_Sequence_Exact,
      Event_Sequence_Range);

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
