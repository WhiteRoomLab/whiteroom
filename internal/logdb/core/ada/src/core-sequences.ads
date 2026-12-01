with Core.Failures;

--  The order of the records of a generation (recover.go, sequence): in a generation after the first, its base records,
--  with the parts 0, 1, ..., and its base-end, all with the sequence number S of its first segment; then the commits
--  S+1, S+2, ... In generation 1, the commits 1, 2, ...
package Core.Sequences with SPARK_Mode, Pure is
   use type Failures.Reason;

   Typ_Commit   : constant Byte := 1;
   Typ_Base     : constant Byte := 2;
   Typ_Base_End : constant Byte := 3;

   type State is record
      Gen  : U64;
      Seq  : U64;        --  of the last record; S in the base
      Base : Boolean;    --  in the base of a generation after the first
      Part : U64;        --  of the next base record
   end record;

   function Fresh (Gen : U64) return State
   is (State'(Gen => Gen, Seq => 0, Base => Gen > 1, Part => 0));

   --  After the record of a checkpoint, which is a commit or a base-end.
   function After_Checkpoint (Gen : U64; Seq : U64) return State
   is (State'(Gen => Gen, Seq => Seq, Base => False, Part => 0));

   --  The sequence number that the first record of the next segment, named by its header, must have.
   function First_Want (Q : State) return U64
   is (if Q.Base then Q.Seq else Q.Seq + 1);

   --  sequence.first: the header of segment Index names First_Seq as that of its first record. In the first segment of
   --  the base, it is S.
   function First_Ok (Q : State; Index : U64; First_Seq : U64) return Boolean
   is ((Q.Base and then Index = 1) or else First_Seq = First_Want (Q));

   function First_Next (Q : State; Index : U64; First_Seq : U64) return State
   is (if Q.Base and then Index = 1 then State'(Q with delta Seq => First_Seq) else Q);

   --  sequence.check: why a record of the type Typ, with the sequence number Seq, the part Part (a base record) or the
   --  parts Ends_Parts of its end (a base-end), cannot be the next one, or None.
   function Check (Q : State; Typ : Byte; Seq : U64; Part : U64; Ends_Parts : U64) return Failures.Reason
   is (if Q.Base
       then
         (if Typ = Typ_Commit
          then Failures.Commit_In_Base
          elsif Seq /= Q.Seq
          then Failures.Seq_Mismatch
          elsif Typ = Typ_Base and then Part /= Q.Part
          then Failures.Part_Mismatch
          elsif Typ = Typ_Base_End and then Ends_Parts /= Q.Part
          then Failures.Base_End_Mismatch
          else Failures.None)
       else
         (if Seq /= Q.Seq + 1
          then Failures.Seq_Mismatch
          elsif Typ /= Typ_Commit and then Q.Gen = 1
          then Failures.Base_In_Gen_1
          elsif Typ /= Typ_Commit
          then Failures.Base_After_End
          else Failures.None));

   --  sequence.advance, after a record that Check has accepted.
   function Advance (Q : State; Typ : Byte; Seq : U64) return State
   is (if Typ = Typ_Base
       then State'(Q with delta Part => Q.Part + 1)
       elsif Typ = Typ_Base_End
       then State'(Q with delta Base => False)
       elsif Typ = Typ_Commit
       then State'(Q with delta Seq => Seq)
       else Q);

   --  sequence.follows: after an invalid frame, a record of the type Typ with the sequence number Seq shows that the
   --  frame is not a torn tail: a commit after the last one, or, in the base, which is synced before its base-end is
   --  written, a record that is not a base record.
   function Follows (Q : State; Typ : Byte; Seq : U64) return Boolean
   is (if Q.Base then Typ /= Typ_Base else Seq > Q.Seq);

   ----------------------------------------------------------------------------------------------------------------
   --  Proof 4. The rules in the words of the format, and the state after a record.

   --  The next record is a base record with the next part, or the base-end that counts the parts, both with the number
   --  S, in the base; a commit with the next number, after it.
   function Allowed (Q : State; Typ : Byte; Seq : U64; Part : U64; Ends_Parts : U64) return Boolean
   is (if Q.Base
       then
         (Typ = Typ_Base and then Seq = Q.Seq and then Part = Q.Part)
         or else (Typ = Typ_Base_End and then Seq = Q.Seq and then Ends_Parts = Q.Part)
       else Typ = Typ_Commit and then Seq = Q.Seq + 1)
   with Ghost;

   --  A record that Check accepts, and the state after it.
   function Rules (Before : State; Typ : Byte; Seq : U64; Part : U64; Ends_Parts : U64; After : State) return Boolean
   is (Typ >= Typ_Commit
       and then Typ <= Typ_Base_End
       and then Check (Before, Typ, Seq, Part, Ends_Parts) = Failures.None
       and then After = Advance (Before, Typ, Seq))
   with Ghost;

   --  The rules say what the format says, and the state follows it.
   procedure Lemma_Rules (Before : State; Typ : Byte; Seq : U64; Part : U64; Ends_Parts : U64; After : State)
   with
     Ghost,
     Pre  => Rules (Before, Typ, Seq, Part, Ends_Parts, After),
     Post =>
       Allowed (Before, Typ, Seq, Part, Ends_Parts)
       and then After.Gen = Before.Gen
       and then (if Before.Base and then Typ = Typ_Base
                 then After.Base and then After.Seq = Before.Seq and then After.Part = Before.Part + 1)
       and then (if Before.Base and then Typ = Typ_Base_End
                 then not After.Base and then After.Seq = Before.Seq and then Ends_Parts = Before.Part)
       and then (if not Before.Base then not After.Base and then After.Seq = Seq and then After.Seq = Before.Seq + 1);
end Core.Sequences;
