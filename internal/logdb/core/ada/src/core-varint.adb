package body Core.Varint with SPARK_Mode is
   procedure Put (B : in out Bytes; From : Offset; V : U64; N : out Count) is
      L : constant Count := Length (V);
   begin
      for K in 0 .. L - 1 loop
         B (From + K) := Group (V, K);
         pragma Loop_Invariant (for all J in 0 .. K => B (From + J) = Group (V, J));
         pragma Loop_Invariant
           (for all J in B'Range => (if J < From or else J > From + K then B (J) = B'Loop_Entry (J)));
      end loop;
      N := L;
   end Put;

   function Decode (B : Bytes; From : Offset) return Decoded is
      N : Count := 1;
   begin
      if From > B'Last then
         return (V => 0, N => 0, R => Short);
      end if;
      --  N counts up to the first byte below 16#80#.
      while B (From + N - 1) >= 16#80# loop
         pragma Loop_Invariant (From + N - 1 <= B'Last);
         pragma Loop_Invariant (for all J in 0 .. N - 1 => B (From + J) >= 16#80#);
         pragma Loop_Variant (Increases => N);
         if From + N - 1 = B'Last then
            return (V => 0, N => 0, R => Short);
         end if;
         if N = 10 then
            return (V => 0, N => 11, R => Bad);
         end if;
         N := N + 1;
      end loop;
      declare
         C : constant Byte := B (From + N - 1);
      begin
         if (N = 10 and then C > 1) or else (N > 1 and then C = 0) then
            return (V => 0, N => N, R => Bad);
         end if;
      end;
      pragma Assert (Length (Value (B, From, N)) = N);
      pragma Assert (for all K in 0 .. N - 1 => B (From + K) = Group (Value (B, From, N), K));
      return (V => Value (B, From, N), N => N, R => Ok);
   end Decode;

   procedure Lemma_Decode_Encoded (B : Bytes; From : Offset; W : U64) is
      L : constant Count := Length (W);
   begin
      pragma Assert (for all K in 0 .. L - 2 => B (From + K) >= 16#80#);
      pragma Assert (B (From + L - 1) < 16#80#);
      pragma Assert (L = 1 or else B (From + L - 1) /= 0);
      pragma Assert (L < 10 or else B (From + 9) <= 1);
      pragma Assert (Terminates (B, From, L));
      pragma Assert (Value (B, From, L) = W);
   end Lemma_Decode_Encoded;
end Core.Varint;
