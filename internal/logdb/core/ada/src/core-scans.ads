with Core.Failures;
with Core.Frames;
with Core.Le;
with Core.Sequences;

--  What the scan of a segment buffer needs of its frames (go_decide.go, scan.segment and findRecord), beside the
--  decoder of a frame (Core.Frames.Parse_Frame): the search for a valid record after a frame that is not one.
package Core.Scans with SPARK_Mode, Pure is
   use Core.Frames;
   use Core.Le;
   use type Failures.Failure_Kind;
   use type Failures.Reason;

   --  Whether a valid record follows (findRecord): a later frame, 8 bytes on from Pos or more, at a multiple of 8
   --  from Pos, that has a good CRC and whose type and sequence number show, to the sequence Q, that the frame at
   --  Pos is not a torn tail.
   function Follows_At (B : Bytes; Pos : Offset; Salt : U64; P : Params; Q : Sequences.State) return Boolean
   is (Crc_Good (B, Pos, Salt, P)
       and then Fits (B, Pos + 8, 9)
       and then Sequences.Follows (Q, B (Pos + 8), Get64 (B, Pos + 9)))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then Pos <= Max_Len;

   --  How many frames findRecord looks at after the one at Pos: those at Pos + 8K, with the 8 bytes of a frame start
   --  before the end of the buffer.
   function Scan_Count (Len : Offset; Pos : Offset) return Offset
   is (if Len >= Pos + 16 then (Len - Pos) / 8 - 1 else 0)
   with
     Pre  => Len <= Max_Len and then Pos <= Max_Len,
     Post =>
       Scan_Count'Result <= Len / 8
       and then (if Scan_Count'Result > 0 then Pos + 8 * Scan_Count'Result + 8 <= Len);

   function No_Valid_Following (B : Bytes; Pos : Offset; Salt : U64; P : Params; Q : Sequences.State) return Boolean
   is (for all K in Offset range 1 .. Scan_Count (B'Length, Pos) => not Follows_At (B, Pos + 8 * K, Salt, P, Q))
   with Ghost, Pre => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Length;

   --  findRecord: the first frame after the one at Pos that shows a valid record follows, as At_Pos, or none.
   procedure Find_Record
     (B : Bytes; Pos : Offset; Salt : U64; P : Params; Q : Sequences.State; Found : out Boolean; At_Pos : out Offset)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Length,
     Post =>
       (if Found
        then
          At_Pos >= Pos + 8
          and then At_Pos <= B'Last
          and then (At_Pos - Pos) mod 8 = 0
          and then Follows_At (B, At_Pos, Salt, P, Q)
          and then (for all K in Offset range 1 .. (At_Pos - Pos) / 8 - 1 =>
                      not Follows_At (B, Pos + 8 * K, Salt, P, Q))
        else
          (for all K in Offset range 1 .. Scan_Count (B'Length, Pos) => not Follows_At (B, Pos + 8 * K, Salt, P, Q))
          and then At_Pos = 0);

   --  The bytes from From on are all zero (allZero of the rest of a segment).
   function All_Zero (B : Bytes; From : Offset) return Boolean
   with
     Pre  => B'First = 0 and then B'Last < Max_Len and then From <= B'Length,
     Post => All_Zero'Result = (for all J in From .. B'Last => B (J) = 0);
end Core.Scans;
