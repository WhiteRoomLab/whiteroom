with Core.Failures;
with Core.Records;

--  The order of the records of a generation as the salvage scan follows it (salvageSeq): like the sequence of a
--  normal read, but records may be missing before the next one that can be read.
package Core.Salvage_Seq with SPARK_Mode, Pure is
   use Core.Records;
   use type Failures.Reason;

   type Seq_State is record
      Gen  : U64;
      Seq  : U64;      --  of the last record, S in the base; 0 if S is not known yet
      Base : Boolean;  --  in the base of a generation after the first
      Part : U64;      --  of the next base record
   end record;

   function Start (Gen : U64) return Seq_State
   is (Seq_State'(Gen => Gen, Seq => 0, Base => Gen > 1, Part => 0));

   --  acceptable: the part of Follow that the type and the sequence number tell, which findNext checks before the CRC.
   function Acceptable (Q : Seq_State; Typ : Byte; Seq : U64) return Boolean
   is (case Typ is
         when Typ_Commit                   => Seq > Q.Seq,
         when Typ_Base | Typ_Base_End      => Q.Base and then (Q.Seq = 0 or else Seq = Q.Seq),
         when others                       => False);

   type Follow_Result is record
      Lost : Boolean;                --  records are missing before this one (the reason is None)
      Why  : Failures.Reason;        --  why it cannot come after the last record, or None
      A1   : U64;
      A2   : U64;
   end record;

   --  follow: Seq is the sequence number of the record, Part the part of a base record, Parts the number of parts that
   --  a base-end record says.
   function Follow (Q : Seq_State; Typ : Byte; Seq, Part, Parts : U64) return Follow_Result
   is (case Typ is
         when Typ_Base | Typ_Base_End =>
           (if not Q.Base and then Q.Gen = 1
            then Follow_Result'(Lost => False, Why => Failures.Base_In_Gen_1, A1 => 0, A2 => 0)
            elsif not Q.Base
            then Follow_Result'(Lost => False, Why => Failures.Base_After_End, A1 => 0, A2 => 0)
            elsif Q.Seq /= 0 and then Seq /= Q.Seq
            then Follow_Result'(Lost => False, Why => Failures.Seq_Mismatch, A1 => Seq, A2 => Q.Seq)
            elsif Typ = Typ_Base and then Part < Q.Part
            then Follow_Result'(Lost => False, Why => Failures.Part_Mismatch, A1 => Part, A2 => Q.Part)
            elsif Typ = Typ_Base_End and then Parts < Q.Part
            then Follow_Result'(Lost => False, Why => Failures.Base_End_Mismatch, A1 => Q.Gen, A2 => 0)
            elsif Typ = Typ_Base
            then Follow_Result'(Lost => Part > Q.Part, Why => Failures.None, A1 => 0, A2 => 0)
            else Follow_Result'(Lost => Parts > Q.Part, Why => Failures.None, A1 => 0, A2 => 0)),
         when Typ_Commit              =>
           (if Seq <= Q.Seq
            then Follow_Result'(Lost => False, Why => Failures.Seq_Mismatch, A1 => Seq, A2 => Q.Seq + 1)
            else Follow_Result'(Lost => Q.Base or else Seq > Q.Seq + 1, Why => Failures.None, A1 => 0, A2 => 0)),
         when others                  =>
           Follow_Result'(Lost => False, Why => Failures.Unknown_Record_Type, A1 => U64 (Typ), A2 => 0))
   with Post => (if Follow'Result.Why = Failures.None then Acceptable (Q, Typ, Seq));

   --  lostRange: the sequence numbers of the records that are missing before the record, which Follow has said: in the
   --  base, S is the number of them all. First is 0 if it is not known.
   function Lost_First (Q : Seq_State) return U64
   is (if Q.Base then Q.Seq else Q.Seq + 1);

   function Lost_Last (Typ : Byte; Seq : U64) return U64
   is (if Typ = Typ_Commit then Seq - 1 else Seq);

   --  advance: the record is the next one.
   function Advance (Q : Seq_State; Typ : Byte; Seq, Part : U64) return Seq_State
   is (case Typ is
         when Typ_Base                => Seq_State'
                                           (Gen  => Q.Gen,
                                            Seq  => Seq,
                                            Base => Q.Base,
                                            Part => (if Part + 1 = 0 then U64'Last else Part + 1)),
         when Typ_Base_End | Typ_Commit => Seq_State'(Gen => Q.Gen, Seq => Seq, Base => False, Part => Q.Part),
         when others                  => Q);
end Core.Salvage_Seq;
