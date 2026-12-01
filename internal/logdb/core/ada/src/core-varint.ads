package Core.Varint with SPARK_Mode, Pure is
   --  The unsigned varint of the engine: binary.Uvarint's encoding, with every value having only one.

   subtype Count is Offset range 1 .. 10;

   function Length (V : U64) return Count
   is (if V < 2**7 then 1
       elsif V < 2**14 then 2
       elsif V < 2**21 then 3
       elsif V < 2**28 then 4
       elsif V < 2**35 then 5
       elsif V < 2**42 then 6
       elsif V < 2**49 then 7
       elsif V < 2**56 then 8
       elsif V < 2**63 then 9
       else 10);

   --  The 7 bits of V at group K, with constant shifts, which the provers take one length at a time.
   function Low (V : U64; K : Offset) return Byte
   is (case K is
         when 0      => Byte (V mod 2**7),
         when 1      => Byte ((V / 2**7) mod 2**7),
         when 2      => Byte ((V / 2**14) mod 2**7),
         when 3      => Byte ((V / 2**21) mod 2**7),
         when 4      => Byte ((V / 2**28) mod 2**7),
         when 5      => Byte ((V / 2**35) mod 2**7),
         when 6      => Byte ((V / 2**42) mod 2**7),
         when 7      => Byte ((V / 2**49) mod 2**7),
         when 8      => Byte ((V / 2**56) mod 2**7),
         when others => Byte (V / 2**63));

   --  Byte K of the encoding of V: its group K, with the high bit when another group follows.
   function Group (V : U64; K : Offset) return Byte
   is (Low (V, K) or (if K + 1 < Length (V) then 16#80# else 0))
   with Pre => K <= 9;

   --  The bytes of B at From are the encoding of V.
   function Encodes (B : Bytes; From : Offset; V : U64) return Boolean
   is (From >= B'First
       and then From <= B'Last
       and then B'Last - From + 1 >= Length (V)
       and then (for all K in 0 .. Length (V) - 1 => B (From + K) = Group (V, K)))
   with Ghost, Pre => B'Last < Offset'Last;

   --  The value of the N bytes at From, the last of which is the only one below 16#80#.
   function Value (B : Bytes; From : Offset; N : Count) return U64
   is (case N is
         when 1  => U64 (B (From)),
         when 2  => U64 (B (From) and 127) or U64 (B (From + 1)) * 2**7,
         when 3  => U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2)) * 2**14,
         when 4  =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3)) * 2**21,
         when 5  =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3) and 127) * 2**21 or U64 (B (From + 4)) * 2**28,
         when 6  =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3) and 127) * 2**21 or U64 (B (From + 4) and 127) * 2**28
           or U64 (B (From + 5)) * 2**35,
         when 7  =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3) and 127) * 2**21 or U64 (B (From + 4) and 127) * 2**28
           or U64 (B (From + 5) and 127) * 2**35 or U64 (B (From + 6)) * 2**42,
         when 8  =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3) and 127) * 2**21 or U64 (B (From + 4) and 127) * 2**28
           or U64 (B (From + 5) and 127) * 2**35 or U64 (B (From + 6) and 127) * 2**42
           or U64 (B (From + 7)) * 2**49,
         when 9  =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3) and 127) * 2**21 or U64 (B (From + 4) and 127) * 2**28
           or U64 (B (From + 5) and 127) * 2**35 or U64 (B (From + 6) and 127) * 2**42
           or U64 (B (From + 7) and 127) * 2**49 or U64 (B (From + 8)) * 2**56,
         when 10 =>
           U64 (B (From) and 127) or U64 (B (From + 1) and 127) * 2**7 or U64 (B (From + 2) and 127) * 2**14
           or U64 (B (From + 3) and 127) * 2**21 or U64 (B (From + 4) and 127) * 2**28
           or U64 (B (From + 5) and 127) * 2**35 or U64 (B (From + 6) and 127) * 2**42
           or U64 (B (From + 7) and 127) * 2**49 or U64 (B (From + 8) and 127) * 2**56
           or U64 (B (From + 9)) * 2**63)
   with Pre => B'Last < Offset'Last and then From >= B'First and then From <= B'Last and then B'Last - From + 1 >= N;

   --  The L bytes at From are a whole encoding that uvarint accepts: continuation bytes, then the last byte, which is
   --  not zero after another byte and is at most 1 in the tenth.
   function Terminates (B : Bytes; From : Offset; L : Count) return Boolean
   is (From >= B'First
       and then From <= B'Last
       and then B'Last - From + 1 >= L
       and then B (From + L - 1) < 16#80#
       and then (for all K in 0 .. L - 2 => B (From + K) >= 16#80#)
       and then (L = 1 or else B (From + L - 1) /= 0)
       and then (L < 10 or else B (From + 9) <= 1))
   with Ghost, Pre => B'Last < Offset'Last;

   procedure Put (B : in out Bytes; From : Offset; V : U64; N : out Count)
   with
     Pre  =>
       B'Last < Offset'Last
       and then From >= B'First
       and then From <= B'Last
       and then B'Last - From + 1 >= Length (V),
     Post =>
       N = Length (V)
       and then Encodes (B, From, V)
       and then (for all J in B'Range => (if J < From or else J >= From + N then B (J) = B'Old (J)));

   type Result is (Ok, Short, Bad);

   --  What ops.go's uvarint returns: N is the length when Ok, 0 when Short, and, when Bad, the magnitude of the
   --  negative number that binary.Uvarint and uvarint return (11 for an eleventh byte, 10 for a tenth over 1, the
   --  length for a last byte of 0 after another).
   type Decoded is record
      V : U64;
      N : Offset;
      R : Result;
   end record;

   function Decode (B : Bytes; From : Offset) return Decoded
   with
     Pre  => B'Last < Offset'Last and then From >= B'First,
     Post =>
       (if Decode'Result.R = Ok
        then
          Decode'Result.N = Length (Decode'Result.V)
          and then Encodes (B, From, Decode'Result.V)
          and then Terminates (B, From, Decode'Result.N)
          and then Decode'Result.V = Value (B, From, Decode'Result.N)
        else
          Decode'Result.V = 0
          and then (if Decode'Result.R = Short then Decode'Result.N = 0 else Decode'Result.N in 2 .. 11))
       and then
         (for all L in Count => (if Terminates (B, From, L) then Decode'Result.R = Ok and then Decode'Result.N = L));

   --  The encoding of W decodes to W.
   procedure Lemma_Decode_Encoded (B : Bytes; From : Offset; W : U64)
   with
     Ghost,
     Pre  => B'Last < Offset'Last and then From >= B'First and then Encodes (B, From, W),
     Post => Decode (B, From) = (V => W, N => Length (W), R => Ok);
end Core.Varint;
