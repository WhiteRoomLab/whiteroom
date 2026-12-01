package body Core.Scans with SPARK_Mode is
   procedure Parse_Frame_At (B : Bytes; Pos : Offset; Salt : U64; P : Params; N : out Offset; F : out Failures.Failure)
   is
      L  : U32;
      LO : Offset;
   begin
      N := 0;
      F := Failures.No_Failure;
      if Pos > B'Last or else B'Last - Pos < 7 then
         F := Failures.Corruption (Failures.Truncated_Record);
         return;
      end if;
      L := Get32 (B, Pos);
      Lemma_Len_At (B, Pos);
      LO := Len_At (B, Pos);
      if L < Min_Body or else L > P.Max_Body then
         F := Failures.Corruption (Failures.Bad_Record_Length, U64 (L));
         return;
      end if;
      N := Frame_Len (LO);
      if B'Last - Pos < N - 1 then
         F := Failures.Corruption (Failures.Truncated_Record);
         return;
      end if;
      if Get32 (B, Pos + 4) /= Frame_Crc (Salt, L, B (Pos + 8 .. Pos + 7 + LO)) then
         F := Failures.Corruption (Failures.Bad_Record_CRC);
         return;
      end if;
      for J in Pos + 8 + LO .. Pos + N - 1 loop
         pragma Loop_Invariant (for all K in Pos + 8 + LO .. J - 1 => B (K) = 0);
         if B (J) /= 0 then
            F := Failures.Corruption (Failures.Nonzero_Padding);
            return;
         end if;
      end loop;
   end Parse_Frame_At;

   procedure Find_Record
     (B : Bytes; Pos : Offset; Salt : U64; P : Params; Q : Sequences.State; Found : out Boolean; At_Pos : out Offset)
   is
      Count : constant Offset := Scan_Count (B'Length, Pos);
      A     : Offset;
      N     : Offset;
      F     : Failures.Failure;
   begin
      Found := False;
      At_Pos := 0;
      for K in 1 .. Count loop
         pragma Loop_Invariant (not Found and then At_Pos = 0);
         pragma Loop_Invariant (for all J in Offset range 1 .. K - 1 => not Follows_At (B, Pos + 8 * J, Salt, P, Q));
         A := Pos + 8 * K;
         Parse_Frame_At (B, A, Salt, P, N, F);
         if not (F.Kind = Failures.Corrupt and then May_Be_Torn (F.Code)) then
            Lemma_Len_Bound (B, A, P);
            pragma Assert (N >= 24 and then B'Last - A >= N - 1);
            if Sequences.Follows (Q, B (A + 8), Get64 (B, A + 9)) then
               Found := True;
               At_Pos := A;
               return;
            end if;
         end if;
      end loop;
   end Find_Record;

   function All_Zero (B : Bytes; From : Offset) return Boolean is
   begin
      for J in From .. B'Last loop
         pragma Loop_Invariant (for all K in From .. J - 1 => B (K) = 0);
         if B (J) /= 0 then
            return False;
         end if;
      end loop;
      return True;
   end All_Zero;
end Core.Scans;
