with Core.Crc;
with Core.Failures;
with Core.Le;

--  The frame of a record in a segment (docs 3.5): the length of the body, the CRC, the body and zeros to a multiple of
--  8. The CRC covers the salt of the segment, the length field and the body.
--
--  The decoder reads a frame at any position of a segment buffer, as the scan of a segment needs. The encoder states
--  the CRC field as the CRC of the body that it is given; the decoder compares the CRC of the bytes it reads. Two
--  slices with the same elements have the same CRC (Core.Crc.Lemma_Model_Equal), so the decoder accepts what the
--  encoder wrote (Lemma_Frame_Round_Trip).
package Core.Frames with SPARK_Mode, Pure is
   use Core.Le;
   use type Failures.Failure_Kind;
   use type Failures.I64;
   use type Failures.Reason;

   Min_Body : constant := 9;

   subtype Bytes_4 is Bytes (0 .. 3);
   subtype Bytes_8 is Bytes (0 .. 7);

   function Le32 (V : U32) return Bytes_4
   is (Bytes_4'
         [Byte (V and 16#FF#), Byte ((V / 2**8) and 16#FF#), Byte ((V / 2**16) and 16#FF#), Byte (V / 2**24)]);

   function Le64 (V : U64) return Bytes_8
   is (Bytes_8'
         [Byte (V and 16#FF#),
          Byte ((V / 2**8) and 16#FF#),
          Byte ((V / 2**16) and 16#FF#),
          Byte ((V / 2**24) and 16#FF#),
          Byte ((V / 2**32) and 16#FF#),
          Byte ((V / 2**40) and 16#FF#),
          Byte ((V / 2**48) and 16#FF#),
          Byte (V / 2**56)]);

   --  The length of the frame of a body of L bytes.
   function Frame_Len (L : Offset) return Offset
   is (8 + (L + 7) / 8 * 8)
   with Pre => L <= Max_Len;

   --  frameCRC: the CRC of the 8 bytes of the salt, the 4 bytes of the length and the body.
   function Frame_Crc (Salt : U64; Length : U32; Payload : Bytes) return U32
   is (Crc.Update (Crc.Update (Crc.Update (0, Le64 (Salt)), Le32 (Length)), Payload))
   with Pre => Payload'Last < Offset'Last;

   --  The length field of the frame at Pos, as an Offset. It is defined in the body, from Get32, and the provers see
   --  only this bound and the lemma: the conversion of a number of 32 bits to an Offset, with the division by 8 of
   --  Frame_Len, made them run for minutes.
   function Len_At (B : Bytes; Pos : Offset) return Offset
   with
     Pre  => B'Last < Max_Len and then Fits (B, Pos, 4),
     Post => Len_At'Result <= 2**32 - 1;

   procedure Lemma_Len_At (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => B'Last < Max_Len and then Fits (B, Pos, 4),
     Post => Len_At (B, Pos) = Offset (Get32 (B, Pos));

   --  The length field at Pos is one that a frame can have.
   function Length_Ok (B : Bytes; Pos : Offset; P : Params) return Boolean
   is (Fits (B, Pos, 8) and then Get32 (B, Pos) >= Min_Body and then Get32 (B, Pos) <= P.Max_Body)
   with Pre => Valid (P);

   --  The length field of a frame, as an Offset, is in the bounds that Length_Ok checks.
   procedure Lemma_Len_Bound (B : Bytes; Pos : Offset; P : Params)
   with
     Ghost,
     Pre  => Valid (P) and then B'Last < Max_Len and then Length_Ok (B, Pos, P),
     Post => Len_At (B, Pos) >= Min_Body and then Len_At (B, Pos) <= Max_Body_Limit;

   --  The bytes at Pos are a whole frame: a length in the bound, the bytes, the CRC of the salt, the length and the
   --  body, and zeros to the end.
   function Valid_Frame (B : Bytes; Pos : Offset; Salt : U64; P : Params) return Boolean
   is (Length_Ok (B, Pos, P)
       and then Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
       and then Get32 (B, Pos + 4) = Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Len_At (B, Pos)))
       and then (for all J in Pos + 8 + Len_At (B, Pos) .. Pos + Frame_Len (Len_At (B, Pos)) - 1 => B (J) = 0))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then Pos <= Max_Len;

   --  What Valid_Frame says, part by part.
   procedure Lemma_Valid_Parts (B : Bytes; Pos : Offset; Salt : U64; P : Params)
   with
     Ghost,
     Pre  => Valid (P) and then B'Last < Max_Len and then Pos <= Max_Len and then Valid_Frame (B, Pos, Salt, P),
     Post =>
       Length_Ok (B, Pos, P)
       and then Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
       and then Get32 (B, Pos + 4) = Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Len_At (B, Pos)))
       and then (for all J in Pos + 8 + Len_At (B, Pos) .. Pos + Frame_Len (Len_At (B, Pos)) - 1 => B (J) = 0);

   --  A crash while the frame was written can leave these (Go's mayBeTorn); the others come after a good CRC.
   function May_Be_Torn (Code : Failures.Reason) return Boolean
   is (Code = Failures.Truncated_Record
       or else Code = Failures.Bad_Record_Length
       or else Code = Failures.Bad_Record_CRC);

   --  The frame at Pos is whole and its length is one that a frame can have, and its CRC is the CRC of the salt, the
   --  length field and the body: whatever its padding is. A frame whose reason is not one that a crash can leave
   --  (May_Be_Torn) has this, and one that is cut or has another CRC does not.
   function Crc_Good (B : Bytes; Pos : Offset; Salt : U64; P : Params) return Boolean
   is (Length_Ok (B, Pos, P)
       and then Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
       and then Get32 (B, Pos + 4) = Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Len_At (B, Pos))))
   with Ghost, Pre => Valid (P) and then B'Last < Max_Len and then Pos <= Max_Len;

   --  parseFrame (and readFrame of the salvage scan) at Pos of B, a segment with the salt. The body is at Pos + 8,
   --  Body_Len long. N is the length of the frame, whenever the length field is valid, also with a reason, and 0
   --  otherwise; Body_Len is the length then and 0 otherwise. The failure has no offset: the caller names the frame.
   procedure Parse_Frame
     (B        : Bytes;
      Pos      : Offset;
      Salt     : U64;
      P        : Params;
      Body_Len : out U32;
      N        : out Offset;
      F        : out Failures.Failure)
   with
     Pre  => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Pos <= B'Length,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (F.Kind = Failures.Ok) = Valid_Frame (B, Pos, Salt, P)
       and then Body_Len = (if Length_Ok (B, Pos, P) then Get32 (B, Pos) else 0)
       and then N = (if Length_Ok (B, Pos, P) then Frame_Len (Len_At (B, Pos)) else 0)
       and then (if F.Kind = Failures.Ok then F.Code = Failures.None)
       and then (if F.Kind = Failures.Corrupt
                 then
                   (F.Code = Failures.Truncated_Record
                    or else F.Code = Failures.Bad_Record_Length
                    or else F.Code = Failures.Bad_Record_CRC
                    or else F.Code = Failures.Nonzero_Padding))
       and then (if not Fits (B, Pos, 8) then F.Code = Failures.Truncated_Record)
       and then (if Fits (B, Pos, 8) and then not Length_Ok (B, Pos, P)
                 then F.Code = Failures.Bad_Record_Length and then F.Args (1) = U64 (Get32 (B, Pos)))
       and then (if F.Code = Failures.Bad_Record_Length
                 then Fits (B, Pos, 8) and then F.Args (1) = U64 (Get32 (B, Pos)))
       and then (if Length_Ok (B, Pos, P) and then not Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
                 then F.Code = Failures.Truncated_Record)
       and then (if Length_Ok (B, Pos, P)
                   and then Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
                   and then Get32 (B, Pos + 4)
                            /= Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Len_At (B, Pos)))
                 then F.Code = Failures.Bad_Record_CRC)
       and then (if F.Kind = Failures.Corrupt and then not May_Be_Torn (F.Code)
                 then
                   F.Code = Failures.Nonzero_Padding
                   and then Length_Ok (B, Pos, P)
                   and then Fits (B, Pos, Frame_Len (Len_At (B, Pos)))
                   and then Get32 (B, Pos + 4)
                            = Frame_Crc (Salt, Get32 (B, Pos), B (Pos + 8 .. Pos + 7 + Len_At (B, Pos))))
       and then F.File_Offset = -1
       and then ((F.Kind = Failures.Corrupt and then May_Be_Torn (F.Code)) = not Crc_Good (B, Pos, Salt, P));

   --  appendFrame: writes the frame of Payload, for a segment with the salt, at the start of Out_B. The CRC field is
   --  the CRC of Payload, the bytes of the body are those of Payload, the rest of the frame is zeros, and the bytes
   --  after the frame are as they were.
   procedure Put_Frame (Out_B : in out Bytes; Salt : U64; Payload : Bytes; N : out Offset)
   with
     Pre  =>
       Out_B'First = 0
       and then Out_B'Last < Max_Len
       and then Payload'Last < Offset'Last
       and then Payload'Length >= Min_Body
       and then Payload'Length <= Max_Body_Limit
       and then Fits (Out_B, 0, Frame_Len (Payload'Length)),
     Post =>
       N = Frame_Len (Payload'Length)
       and then Get32 (Out_B, 0) = U32 (Payload'Length)
       and then Get32 (Out_B, 4) = Frame_Crc (Salt, U32 (Payload'Length), Payload)
       and then (for all K in Offset range 0 .. Payload'Length - 1 => Out_B (8 + K) = Payload (Payload'First + K))
       and then (for all J in Offset range 8 + Payload'Length .. N - 1 => Out_B (J) = 0)
       and then (for all J in Out_B'Range => (if J >= N then Out_B (J) = Out_B'Old (J)));

   --  Proof 2: E is what Put_Frame wrote for Payload, of L bytes. The decoder accepts it, with the body where the
   --  encoder put it.
   procedure Lemma_Frame_Round_Trip (E : Bytes; Salt : U64; P : Params; Payload : Bytes; L : U32)
   with
     Ghost,
     Pre  =>
       Valid (P)
       and then E'First = 0
       and then E'Last < Max_Len
       and then Payload'Last < Offset'Last
       and then L >= Min_Body
       and then L <= P.Max_Body
       and then Payload'Length = Offset (L)
       and then Fits (E, 0, Frame_Len (Offset (L)))
       and then Get32 (E, 0) = L
       and then Get32 (E, 4) = Frame_Crc (Salt, L, Payload)
       and then (for all K in Offset range 0 .. Offset (L) - 1 => E (8 + K) = Payload (Payload'First + K))
       and then (for all J in Offset range 8 + Offset (L) .. Frame_Len (Offset (L)) - 1 => E (J) = 0),
     Post => Valid_Frame (E, 0, Salt, P);

   --  Proof 2: a frame that decodes is written again as the same bytes: the encoder is given the very bytes that the
   --  decoder checked.
   procedure Lemma_Frame_Reencode (B : Bytes; Salt : U64; P : Params)
   with
     Ghost,
     Pre => Valid (P) and then B'First = 0 and then B'Last < Max_Len and then Valid_Frame (B, 0, Salt, P);
end Core.Frames;
