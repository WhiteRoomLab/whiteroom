with Core.Failures;
with Core.Frames;
with Core.Le;
with Core.Sequences;

--  What the scan of a segment buffer needs of its frames (recover.go, scan.segment and findRecord): a frame at any
--  position of the buffer, and the search for a valid record after a frame that is not one.
package Core.Scans with SPARK_Mode, Pure is
   use Core.Frames;
   use Core.Le;
   use type Failures.Failure_Kind;
   use type Failures.I64;
   use type Failures.Reason;

   --  The frame at Pos is whole and its length is one that a frame can have, and its CRC is the CRC of the salt, the
   --  length field and the body: whatever its padding is. A frame whose reason is not one that a crash can leave
   --  (May_Be_Torn) has this, and one that is cut or has another CRC does not.
   function Crc_Good (B : Bytes; Pos : Offset; Salt : U64; P : Params) return Boolean
   is (Length_Ok (B, Pos, P)
       and then Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
       and then Get32 (B, Pos + 4) = Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Len_At (B, Pos))))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then Pos <= Max_Len;

   --  parseFrame at Pos of B: Parse_Frame of the bytes from Pos. N is the length of the frame, whenever the length
   --  field is valid, also with a reason, and 0 otherwise. The failure has no offset: the caller names the frame.
   procedure Parse_Frame_At (B : Bytes; Pos : Offset; Salt : U64; P : Params; N : out Offset; F : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Length,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = Valid_Frame (B, Pos, Salt, P)
       and then N = (if Length_Ok (B, Pos, P) then Frame_Len (Len_At (B, Pos)) else 0)
       and then (if F.Kind = Failures.Ok then F.Code = Failures.None)
       and then (if F.Kind = Failures.Corrupt
                 then
                   (F.Code = Failures.Truncated_Record
                    or else F.Code = Failures.Bad_Record_Length
                    or else F.Code = Failures.Bad_Record_CRC
                    or else F.Code = Failures.Nonzero_Padding))
       and then (if F.Code = Failures.Bad_Record_Length
                 then Fits (B, Pos, 8) and then F.Args (1) = U64 (Get32 (B, Pos)))
       and then F.File_Offset = -1
       and then ((F.Kind = Failures.Corrupt and then May_Be_Torn (F.Code)) = not Crc_Good (B, Pos, Salt, P));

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
