package body Core.Scans with SPARK_Mode is
   procedure Find_Record
     (B : Bytes; Pos : Offset; Salt : U64; P : Params; Q : Sequences.State; Found : out Boolean; At_Pos : out Offset)
   is
      Count : constant Offset := Scan_Count (B'Length, Pos);
      A     : Offset;
      Bl    : U32;
      N     : Offset;
      F     : Failures.Failure;
   begin
      Found := False;
      At_Pos := 0;
      for K in 1 .. Count loop
         pragma Loop_Invariant (not Found and then At_Pos = 0);
         pragma Loop_Invariant (for all J in Offset range 1 .. K - 1 => not Follows_At (B, Pos + 8 * J, Salt, P, Q));
         A := Pos + 8 * K;
         Parse_Frame (B, A, Salt, P, Bl, N, F);
         if not (F.Kind = Failures.Corrupt and then May_Be_Torn (F.Code)) then
            Lemma_Len_Bound (B, A, P);
            pragma Assert (N >= 24 and then B'Last - A >= N - 1 and then Bl >= Min_Body);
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
