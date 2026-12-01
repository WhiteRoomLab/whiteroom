with Core.Le;

package body Core.Decisions with SPARK_Mode is
   use Core.Le;

   Header_Size : constant := 64;
   Max_Pos     : constant := 2**62;

   ----------------------------------------------------------------------------------------------------------------
   --  What the steps share. The conversions between the numbers of the files (U64) and the positions (Offset) are
   --  made here, each in its own small proof.

   procedure Fail
     (C : in out Context; Ev : out Event; Path : Path_Kind; Gen : U64; Seg : U64; F : Failures.Failure)
   with Post => C = (C'Old with delta Phase => Ph_Finished) and then Ev.Kind = Ev_Fail;

   procedure Ask_Read
     (C    : in out Context;
      Ev   : out Event;
      Gen  : U64;
      Seg  : U64;
      To   : I64;
      Head : Boolean;
      Next : Phase_Kind)
   with
     Pre  => To >= -1,
     Post =>
       C = (C'Old with delta Phase => Next, Ask_Max => C.Ask_Max)
       and then C.Ask_Max >= -1
       and then Ev.Kind = Ev_Read;

   --  The position of the segment with the index Seg among Count segments of a generation, or 0 if it is none.
   function Seg_Idx (Seg : U64; Count : Offset) return Offset
   with Post => Seg_Idx'Result <= Count;

   --  The position that the offset V names in Len bytes, if it names one.
   procedure To_Pos (V : U64; Len : Offset; Ok : out Boolean; Pos : out Offset)
   with Post => (if Ok then Pos < Len else Pos = 0);

   --  The end of the records of Blen bytes that the end End_Off of a record bounds.
   function Cap_End (Blen : Offset; End_Off : U64) return Offset
   with Post => Cap_End'Result <= Blen;

   function Read_To (Lim : Headers.Head_Slot) return I64
   with Pre => Lim.End_Off <= Headers.Max_Int64, Post => Read_To'Result >= 0;

   --  atHead: the last record of the state is the one that the head names.
   function At_Head (C : Context; Lim : Headers.Head_Slot) return Boolean;

   --  A position as a number of a file.
   function Pos_Num (O : Offset) return U64;

   --  Where the records of the bytes of the segment under scan end: those that the head's record ends, in its segment.
   function Region_End (C : Context; Inp : Inputs; Off : Offset) return Offset
   with
     Pre  => (if C.Capped then Inp.Has_Lim) and then C.Blen <= Max_Len and then Off <= C.Blen,
     Post =>
       Region_End'Result <= C.Blen
       and then Region_End'Result >= Off
       and then (Region_End'Result = C.Blen or else (C.Capped and then C.I + 1 = C.Scan_Cnt));

   procedure Frame_In
     (Buf  : Bytes;
      E    : Offset;
      Pos  : Offset;
      Salt : U64;
      P    : Params;
      N    : out Offset;
      BL   : out Offset;
      Crc  : out U32;
      F    : out Failures.Failure)
   with
     Pre  => Valid (P) and then Buf'First = 0 and then Buf'Last < Max_Len and then E <= Buf'Length and then Pos <= E,
     Post =>
       (F.Kind = Failures.Ok or else F.Kind = Failures.Corrupt)
       and then (if F.Kind = Failures.Ok
                 then
                   N >= 24
                   and then BL >= 9
                   and then BL <= N - 8
                   and then N <= E - Pos
                   and then F.Code = Failures.None)
       and then (if F.Kind = Failures.Corrupt
                 then
                   (F.Code = Failures.Truncated_Record
                    or else F.Code = Failures.Bad_Record_Length
                    or else F.Code = Failures.Bad_Record_CRC
                    or else F.Code = Failures.Nonzero_Padding))
       and then F.File_Offset = -1
       and then (if E = Buf'Length
                 then
                   ((F.Kind = Failures.Corrupt and then Frames.May_Be_Torn (F.Code))
                    = not Crc_Good (Buf, Pos, Salt, P)));

   procedure Fresh_Start (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event)
   with
     Pre  =>
       Env_Ok (Inp, Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Blen)
       and then Mode_Ok (C, Inp)
       and then (C.Phase = Ph_Gen or else C.Phase = Ph_Ck_Read or else C.Phase = Ph_Ck_Body),
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None;

   procedure Not_Paired (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event)
   with
     Pre  =>
       Env_Ok (Inp, Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Blen)
       and then Mode_Ok (C, Inp)
       and then Inp.Has_Ck
       and then (C.Phase = Ph_Gen or else C.Phase = Ph_Ck_Read or else C.Phase = Ph_Ck_Body),
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None;

   procedure End_Of_Scan (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event)
   with
     Pre  =>
       Env_Ok (Inp, Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Blen)
       and then (C.Phase = Ph_Seg_Read or else C.Phase = Ph_Next_Seg),
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None
       and then C.Cut = C'Old.Cut
       and then C.Remove = C'Old.Remove
       and then C.I = C'Old.I
       and then C.Scan_Cnt = C'Old.Scan_Cnt
       and then C.Count = C'Old.Count
       and then C.Capped = C'Old.Capped
       and then C.Base_Only = C'Old.Base_Only
       and then C.Stopped = C'Old.Stopped
       and then (C.Phase = Ph_First_Read or else C.Phase = Ph_Gen or else C.Phase = Ph_Finished);

   --  A segment is done: its end is Off, and one before the last has records. The scan goes on with the next one.
   procedure Finish_Segment (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event)
   with
     Pre  => Env_Ok (Inp, Segs) and then Valid_Ctx (C, Inp, Segs'Length, Blen) and then C.Phase = Ph_Scan,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None
       and then C.Cut = C'Old.Cut
       and then C.Remove = C'Old.Remove
       and then C.Scan_Cnt = C'Old.Scan_Cnt
       and then C.Count = C'Old.Count
       and then C.Capped = C'Old.Capped
       and then C.Base_Only = C'Old.Base_Only
       and then C.Stopped = C'Old.Stopped
       and then (if C.Phase = Ph_Next_Seg
                 then C.I = C'Old.I + 1 and then Ev.Kind = Ev_Segment_End
                 else C.Phase = Ph_Finished);

   procedure Gen_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event)
   with
     Pre  =>
       Env_Ok (Inp, Segs)
       and then Sorted (Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Blen)
       and then C.Phase = Ph_Gen,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None;

   procedure Ck_Read_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase = Ph_Ck_Read,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None;

   procedure Ck_Body_Step
     (C    : in out Context;
      Inp  : Inputs;
      Segs : Seg_List;
      Blen : Offset;
      Info : Records.Body_Info;
      F    : Failures.Failure;
      Ev   : out Event)
   with
     Pre  =>
       Env_Ok (Inp, Segs) and then Valid_Ctx (C, Inp, Segs'Length, Blen) and then C.Phase = Ph_Ck_Body,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None;

   procedure Ck_Lstat_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event)
   with
     Pre  =>
       Buf'First = 0
       and then Buf'Last < Max_Len
       and then Env_Ok (Inp, Segs)
       and then Valid_Ctx (C, Inp, Segs'Length, Buf'Length)
       and then C.Phase = Ph_Ck_Lstat,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Buf'Length)
       and then Ev.Kind /= Ev_None;

   procedure Next_Seg_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event)
   with
     Pre  => Env_Ok (Inp, Segs) and then Valid_Ctx (C, Inp, Segs'Length, Blen) and then C.Phase = Ph_Next_Seg,
     Post =>
       Bounds_Ok (C, Segs'Length)
       and then Gen_Ok (C, Inp)
       and then Phase_Ok (C, Inp, Blen)
       and then Ev.Kind /= Ev_None;

   ----------------------------------------------------------------------------------------------------------------

   --  A number of 64 bits is a position if it is at most 2**62, and is compared with another position, never with
   --  the number of a position (the provers do not manage that).
   function Seg_Idx (Seg : U64; Count : Offset) return Offset is
   begin
      if Seg >= 1 and then Seg <= Max_Pos then
         declare
            O : constant Offset := Offset (Seg);
         begin
            if O <= Count then
               return O;
            end if;
         end;
      end if;
      return 0;
   end Seg_Idx;

   procedure To_Pos (V : U64; Len : Offset; Ok : out Boolean; Pos : out Offset) is
   begin
      Ok := False;
      Pos := 0;
      if V <= Max_Pos then
         declare
            O : constant Offset := Offset (V);
         begin
            if O < Len then
               Ok := True;
               Pos := O;
            end if;
         end;
      end if;
   end To_Pos;

   function Cap_End (Blen : Offset; End_Off : U64) return Offset is
   begin
      if End_Off <= Max_Pos then
         declare
            O : constant Offset := Offset (End_Off);
         begin
            if O < Blen then
               return O;
            end if;
         end;
      end if;
      return Blen;
   end Cap_End;

   function Read_To (Lim : Headers.Head_Slot) return I64 is
   begin
      return I64 (Lim.End_Off);
   end Read_To;

   function Pos_Num (O : Offset) return U64 is
   begin
      return U64 (O);
   end Pos_Num;

   function At_Head (C : Context; Lim : Headers.Head_Slot) return Boolean is
   begin
      return
        C.Gen = Lim.Gen
        and then C.St_Seq = Lim.Seq
        and then C.St_Seg = Lim.Seg
        and then Lim.End_Off <= Max_Pos
        and then Offset (Lim.End_Off) = C.St_End
        and then C.St_Crc = Lim.Rec_Crc;
   end At_Head;

   function Region_End (C : Context; Inp : Inputs; Off : Offset) return Offset is
   begin
      if C.Capped and then C.I + 1 = C.Scan_Cnt then
         return Offset'Max (Off, Cap_End (C.Blen, Inp.Lim.End_Off));
      end if;
      return C.Blen;
   end Region_End;

   procedure Fail
     (C : in out Context; Ev : out Event; Path : Path_Kind; Gen : U64; Seg : U64; F : Failures.Failure)
   is
   begin
      Ev := Event'(Null_Event with delta Kind => Ev_Fail, Path => Path, Gen => Gen, Seg => Seg, Fail => F);
      C.Phase := Ph_Finished;
   end Fail;

   procedure Ask_Read
     (C    : in out Context;
      Ev   : out Event;
      Gen  : U64;
      Seg  : U64;
      To   : I64;
      Head : Boolean;
      Next : Phase_Kind)
   is
   begin
      Ev := Event'(Null_Event with delta Kind => Ev_Read, Gen => Gen, Seg => Seg, Read_To => To, Head_Read => Head);
      C.Ask_Max := (if Head then 64 elsif To > I64 (Max_Len) then I64 (Max_Len) else To);
      C.Phase := Next;
   end Ask_Read;

   procedure Frame_In
     (Buf  : Bytes;
      E    : Offset;
      Pos  : Offset;
      Salt : U64;
      P    : Params;
      N    : out Offset;
      BL   : out Offset;
      Crc  : out U32;
      F    : out Failures.Failure)
   is
   begin
      BL := 0;
      Crc := 0;
      if E = Buf'Length then
         Parse_Frame_At (Buf, Pos, Salt, P, N, F);
         if F.Kind = Failures.Ok then
            Frames.Lemma_Valid_Parts (Buf, Pos, Salt, P);
            Frames.Lemma_Len_Bound (Buf, Pos, P);
            Frames.Lemma_Len_At (Buf, Pos);
            BL := Frames.Len_At (Buf, Pos);
            Crc := Get32 (Buf, Pos + 4);
         end if;
      else
         declare
            View : Bytes renames Buf (0 .. E - 1);
         begin
            Parse_Frame_At (View, Pos, Salt, P, N, F);
            if F.Kind = Failures.Ok then
               Frames.Lemma_Valid_Parts (View, Pos, Salt, P);
               Frames.Lemma_Len_Bound (View, Pos, P);
               Frames.Lemma_Len_At (View, Pos);
               BL := Frames.Len_At (View, Pos);
               Crc := Get32 (View, Pos + 4);
            end if;
         end;
      end if;
   end Frame_In;

   ----------------------------------------------------------------------------------------------------------------

   procedure Begin_Decision (C : out Context; N : Offset) is
   begin
      C :=
        Context'
          (Phase     => Ph_Gen,
           Hi        => N,
           Gen       => 0,
           Lo        => 0,
           Count     => 0,
           Gap       => 0,
           Ours      => False,
           Via_Ck    => False,
           Capped    => False,
           Base_Only => False,
           Shortcut  => False,
           Ck_Idx    => 0,
           Lim_Idx   => 0,
           Scan_Cnt  => 0,
           I         => 0,
           Blen      => 0,
           Ask_Max   => -1,
           Off       => 0,
           E         => 0,
           Version   => 0,
           First_Seq => 0,
           Salt      => 0,
           Seg_Recs  => 0,
           Total     => 0,
           Q         => Sequences.Fresh (0),
           St_Seq    => 0,
           St_Seg    => 0,
           St_End    => 0,
           St_Crc    => 0,
           Stopped   => False,
           Cut       => -1,
           Remove    => 0,
           Last_Seg  => 0,
           Last_End  => 0,
           Ck_Stat   => Ckp_As_Read,
           Pend_Off  => 0,
           Pend_Len  => 0,
           Pend_Body => 0,
           Pend_Crc  => 0);
   end Begin_Decision;

   --  recover: a fresh scan of the generation, which the scanner may refuse.
   procedure Fresh_Start (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event) is
      pragma Unreferenced (Inp, Segs, Blen);
   begin
      if C.Capped and then C.Lim_Idx = 0 then
         Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
         return;
      end if;
      C.Scan_Cnt := (if C.Capped then C.Lim_Idx else C.Count);
      C.Via_Ck := False;
      C.Shortcut := False;
      C.I := 0;
      C.Stopped := False;
      C.Cut := -1;
      C.Remove := 0;
      C.Total := 0;
      C.Seg_Recs := 0;
      C.Q := Sequences.Fresh (C.Gen);
      C.St_Seq := 0;
      C.St_Seg := 1;
      C.St_End := Header_Size;
      C.St_Crc := 0;
      C.Phase := Ph_Next_Seg;
      Ev := Event'(Null_Event with delta Kind => Ev_Generation, Gen => C.Gen);
   end Fresh_Start;

   --  recover: the checkpoint is not in the log of its generation.
   procedure Not_Paired (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event) is
   begin
      if C.Gen = 1 then
         Fail
           (C, Ev, Ckp_Path, 0, 0,
            Failures.Failure'
              (Failures.Corruption (Failures.Not_In_Log) with delta
                 Args => [Inp.Ck.Seq, Inp.Ck.Gen, Inp.Ck.Seg, Inp.Ck.Off]));
      else
         Fresh_Start (C, Inp, Segs, Blen, Ev);
      end if;
   end Not_Paired;

   --  What recover and decide do when the scan of the generation is over.
   procedure End_Of_Scan (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event) is
      pragma Unreferenced (Segs, Blen);
      Complete : constant Boolean := not C.Q.Base;
      Found    : Boolean := False;
   begin
      if C.Via_Ck then
         if C.Capped and then not C.Shortcut and then not At_Head (C, Inp.Lim) then
            Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
            return;
         end if;
         Found := True;
      elsif C.Capped and then not Complete then
         Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
         return;
      elsif not Complete then
         null;
      elsif C.Ours then
         Fail
           (C, Ev, Ckp_Path, 0, 0,
            Failures.Failure'
              (Failures.Corruption (Failures.Not_In_Log) with delta
                 Args => [Inp.Ck.Seq, Inp.Ck.Gen, Inp.Ck.Seg, Inp.Ck.Off]));
         return;
      elsif C.Capped and then not At_Head (C, Inp.Lim) then
         Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
         return;
      else
         Found := True;
      end if;
      if Found then
         C.Ck_Stat := (if not Inp.Has_Ck then Ckp_As_Read elsif Inp.Ck.Gen < C.Gen then Ckp_Stale else Ckp_Used);
         Ask_Read (C, Ev, C.Gen, 1, 64, True, Ph_First_Read);
      elsif C.Gap > 0 then
         Fail (C, Ev, Log_Path, 0, 0, Failures.Corruption (Failures.Missing_Segment, C.Gap, C.Gen));
      else
         C.Hi := C.Lo;
         C.Phase := Ph_Gen;
         Ev := Event'(Null_Event with delta Kind => Ev_Ignored, Gen => C.Gen);
      end if;
   end End_Of_Scan;

   --  A segment is done: seg.end is Off, and a segment before the last has records.
   procedure Finish_Segment (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event) is
      pragma Unreferenced (Inp, Blen);
      Index : constant U64 := Segs (C.Lo + C.I).Index;
   begin
      if C.I + 1 /= C.Scan_Cnt and then C.Seg_Recs = 0 then
         Fail (C, Ev, Seg_Path, C.Gen, Index, Failures.Corruption (Failures.No_Records));
         return;
      end if;
      C.Last_Seg := Index;
      C.Last_End := C.Off;
      C.I := C.I + 1;
      C.Phase := Ph_Next_Seg;
      Ev :=
        Event'
          (Null_Event with delta
             Kind      => Ev_Segment_End,
             Gen       => C.Gen,
             Seg       => Index,
             Version   => C.Version,
             First_Seq => C.First_Seq,
             Salt      => C.Salt,
             Pos       => C.Off,
             Records   => C.Seg_Recs);
   end Finish_Segment;

   procedure Gen_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event) is
      G     : U64;
      Lo    : Offset;
      Count : Offset;
      Kept  : Offset;
      Gap   : U64 := 0;
      Gap2  : U64;
      Last  : U64;
   begin
      if C.Hi = 0 then
         if Inp.Has_Ck then
            Fail (C, Ev, Ckp_Path, 0, 0, Failures.Corruption (Failures.Names_Incomplete, Inp.Ck.Gen));
         else
            Fail (C, Ev, Log_Path, 0, 0, Failures.Corruption (Failures.No_Complete_Generation));
         end if;
         return;
      end if;
      G := Segs (C.Hi - 1).Gen;
      Lo := Group_Start (Segs, C.Hi);
      if Inp.Has_Ck and then Inp.Ck.Gen > G then
         Fail (C, Ev, Ckp_Path, 0, 0, Failures.Corruption (Failures.Names_Incomplete, Inp.Ck.Gen));
         return;
      end if;
      if Inp.Has_Lim and then Inp.Lim.Gen > G then
         Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
         return;
      end if;
      Count := C.Hi - Lo;
      if Inp.Has_Lim and then Inp.Lim.Gen = G then
         Last := Inp.Lim.Seg;
         if Inp.Has_Ck and then Inp.Ck.Gen = G then
            Last := U64'Max (Last, Inp.Ck.Seg);
         end if;
         Count := Up_To (Segs, Lo, C.Hi, Last);
      elsif Inp.Has_Lim then
         Before_Gap (Segs, Lo, Count, Kept, Gap);
         Count := Kept;
      end if;
      Before_Gap (Segs, Lo, Count, Kept, Gap2);
      if Gap2 > 0 then
         Fail (C, Ev, Log_Path, 0, 0, Failures.Corruption (Failures.Missing_Segment, Gap2, G));
         return;
      end if;
      pragma Assert (Kept = Count);
      C.Gen := G;
      C.Lo := Lo;
      C.Count := Count;
      C.Gap := Gap;
      C.Ours := Inp.Has_Ck and then Inp.Ck.Gen = G;
      C.Capped := Inp.Has_Lim and then Inp.Lim.Gen = G;
      C.Base_Only := Inp.Has_Lim and then Inp.Lim.Gen < G;
      C.Ck_Idx := (if C.Ours then Seg_Idx (Inp.Ck.Seg, Count) else 0);
      C.Lim_Idx := (if C.Capped then Seg_Idx (Inp.Lim.Seg, Count) else 0);
      C.Scan_Cnt := 0;
      C.I := 0;
      if C.Ours then
         if C.Ck_Idx >= 1 then
            Ask_Read (C, Ev, G, Inp.Ck.Seg, -1, False, Ph_Ck_Read);
         else
            Not_Paired (C, Inp, Segs, Blen, Ev);
         end if;
      else
         Fresh_Start (C, Inp, Segs, Blen, Ev);
      end if;
   end Gen_Step;

   --  pairs, up to the body of the record of the checkpoint, which Go parses.
   procedure Ck_Read_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event) is
      H     : Headers.Seg_Header;
      F     : Failures.Failure;
      N     : Offset;
      BL    : Offset;
      Crc   : U32;
      In_Of : Boolean;
      Pos   : Offset;
   begin
      C.Blen := Buf'Length;
      Headers.Parse_Seg_Header (Buf, Inp.P, C.Gen, Inp.Ck.Seg, H, F);
      To_Pos (Inp.Ck.Off, Buf'Length, In_Of, Pos);
      if F.Kind = Failures.Version then
         Fail (C, Ev, Seg_Path, C.Gen, Inp.Ck.Seg, F);
      elsif F.Kind /= Failures.Ok
        or else H.First_Seq > Inp.Ck.Seq
        or else (Inp.Ck.Off = Header_Size and then H.First_Seq /= Inp.Ck.Seq)
        or else not In_Of
      then
         Not_Paired (C, Inp, Segs, Buf'Length, Ev);
      else
         Frame_In (Buf, Buf'Length, Pos, H.Salt, Inp.P, N, BL, Crc, F);
         if F.Kind /= Failures.Ok or else Crc /= Inp.Ck.Rec_Crc then
            Not_Paired (C, Inp, Segs, Buf'Length, Ev);
         else
            C.Version := H.Version;
            C.First_Seq := H.First_Seq;
            C.Salt := H.Salt;
            C.Pend_Off := Pos;
            C.Pend_Len := N;
            C.Pend_Body := BL;
            C.Pend_Crc := Crc;
            C.Phase := Ph_Ck_Body;
            Ev := Event'(Null_Event with delta Kind => Ev_Need_Body);
         end if;
      end if;
   end Ck_Read_Step;

   --  pairs, from the body on; and fromCheckpoint up to the sizes of the segments before the record.
   procedure Ck_Body_Step
     (C    : in out Context;
      Inp  : Inputs;
      Segs : Seg_List;
      Blen : Offset;
      Info : Records.Body_Info;
      F    : Failures.Failure;
      Ev   : out Event)
   is
   begin
      if F.Kind /= Failures.Ok
        or else Info.Seq /= Inp.Ck.Seq
        or else (Info.Typ /= Sequences.Typ_Commit and then (C.Gen = 1 or else Info.Typ /= Sequences.Typ_Base_End))
      then
         Not_Paired (C, Inp, Segs, Blen, Ev);
         return;
      end if;
      C.Via_Ck := True;
      C.Q := Sequences.After_Checkpoint (C.Gen, Inp.Ck.Seq);
      C.St_Seq := Inp.Ck.Seq;
      C.St_Seg := Inp.Ck.Seg;
      C.St_End := C.Pend_Off + C.Pend_Len;
      C.St_Crc := Inp.Ck.Rec_Crc;
      C.Stopped := False;
      C.Cut := -1;
      C.Remove := 0;
      C.Total := 0;
      C.Seg_Recs := 1;
      C.Shortcut := False;
      C.Phase := Ph_Ck_Lstat;
      Ev :=
        Event'
          (Null_Event with delta
             Kind      => Ev_From_Checkpoint,
             Gen       => C.Gen,
             Seg       => Inp.Ck.Seg,
             Version   => C.Version,
             First_Seq => C.First_Seq,
             Salt      => C.Salt,
             Pos       => C.St_End);
   end Ck_Body_Step;

   --  fromCheckpoint, after the sizes: the scanner, the use of the checkpoint as it is, or the scan of the records
   --  after its own.
   procedure Ck_Lstat_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event) is
   begin
      if C.Capped and then C.Lim_Idx = 0 then
         Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
         return;
      end if;
      C.Scan_Cnt := (if C.Capped then C.Lim_Idx else C.Count);
      if C.Base_Only or else (C.Capped and then Inp.Lim.Seq <= Inp.Ck.Seq) then
         if C.Capped and then Inp.Lim.Seq = Inp.Ck.Seq and then not At_Head (C, Inp.Lim) then
            Fail (C, Ev, Head_Path, 0, 0, Failures.Corruption (Failures.Head_Mismatch));
            return;
         end if;
         C.Shortcut := True;
         C.Last_Seg := Inp.Ck.Seg;
         C.Last_End := C.St_End;
         C.I := C.Scan_Cnt;
         C.Phase := Ph_Next_Seg;
         Ev :=
           Event'
             (Null_Event with delta
                Kind      => Ev_Segment_End,
                Gen       => C.Gen,
                Seg       => Inp.Ck.Seg,
                Version   => C.Version,
                First_Seq => C.First_Seq,
                Salt      => C.Salt,
                Pos       => C.St_End,
                Records   => 1);
         return;
      end if;
      C.I := Offset'Min (C.Ck_Idx - 1, C.Scan_Cnt);
      if C.I >= C.Scan_Cnt then
         C.Phase := Ph_Next_Seg;
         End_Of_Scan (C, Inp, Segs, Buf'Length, Ev);
         return;
      end if;
      C.Off := C.St_End;
      C.E := Region_End (C, Inp, C.Off);
      C.Phase := Ph_Scan;
      Scan_Step (C, Inp, Segs, Buf, Ev);
   end Ck_Lstat_Step;

   --  The next segment of the scan, or its end.
   procedure Next_Seg_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Blen : Offset; Ev : out Event) is
   begin
      if C.I < C.Scan_Cnt and then not C.Stopped and then not (C.Base_Only and then not C.Q.Base) then
         declare
            Index : constant U64 := Segs (C.Lo + C.I).Index;
         begin
            Ask_Read
              (C,
               Ev,
               C.Gen,
               Index,
               (if C.Capped and then C.I + 1 = C.Scan_Cnt then Read_To (Inp.Lim) else -1),
               False,
               Ph_Seg_Read);
         end;
      else
         End_Of_Scan (C, Inp, Segs, Blen, Ev);
      end if;
   end Next_Seg_Step;

   procedure Seg_Read_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event) is
      Index   : constant U64 := Segs (C.Lo + C.I).Index;
      Removes : constant Boolean := not C.Base_Only;
      H       : Headers.Seg_Header;
      F       : Failures.Failure;
   begin
      C.Blen := Buf'Length;
      Headers.Parse_Seg_Header (Buf, Inp.P, C.Gen, Index, H, F);
      if F.Kind = Failures.Ok then
         if not Sequences.First_Ok (C.Q, Index, H.First_Seq) then
            Fail
              (C, Ev, Seg_Path, C.Gen, Index,
               Failures.Corruption (Failures.Bad_First_Seq, H.First_Seq, Sequences.First_Want (C.Q)));
            return;
         end if;
         C.Q := Sequences.First_Next (C.Q, Index, H.First_Seq);
         C.Version := H.Version;
         C.First_Seq := H.First_Seq;
         C.Salt := H.Salt;
         C.Off := Header_Size;
         C.Seg_Recs := 0;
         C.E := Region_End (C, Inp, Header_Size);
         C.Phase := Ph_Scan;
         Scan_Step (C, Inp, Segs, Buf, Ev);
      elsif F.Kind = Failures.Corrupt
        and then not C.Capped
        and then C.I + 1 = C.Scan_Cnt
        and then All_Zero (Buf, Offset'Min (Buf'Length, Header_Size))
        and then (Index > 1 or else C.Q.Base)
      then
         End_Of_Scan (C, Inp, Segs, Buf'Length, Ev);
         C.Stopped := True;
         if Removes then
            C.Remove := Index;
         end if;
      else
         Fail (C, Ev, Seg_Path, C.Gen, Index, F);
      end if;
   end Seg_Read_Step;

   procedure Scan_Step (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Ev : out Event) is
      Index  : constant U64 := Segs (C.Lo + C.I).Index;
      N      : Offset;
      BL     : Offset;
      Crc    : U32;
      F      : Failures.Failure;
      Found  : Boolean;
      At_Pos : Offset;
      Off0   : constant Offset := C.Off;
      Cuts   : constant Boolean := not C.Base_Only;
   begin
      if C.Off >= C.E or else (C.Base_Only and then not C.Q.Base) then
         Finish_Segment (C, Inp, Segs, Buf'Length, Ev);
         return;
      end if;
      Frame_In (Buf, C.E, C.Off, C.Salt, Inp.P, N, BL, Crc, F);
      if F.Kind = Failures.Ok then
         C.Pend_Off := C.Off;
         C.Pend_Len := N;
         C.Pend_Body := BL;
         C.Pend_Crc := Crc;
         C.Phase := Ph_Rec_Body;
         Ev := Event'(Null_Event with delta Kind => Ev_Need_Body);
      elsif C.Capped and then C.I + 1 = C.Scan_Cnt and then F.Code = Failures.Truncated_Record then
         --  The frame goes on after the end that the head names: the caller finds that they differ.
         Finish_Segment (C, Inp, Segs, Buf'Length, Ev);
         C.Stopped := True;
      elsif C.Capped or else C.I + 1 /= C.Scan_Cnt or else not Frames.May_Be_Torn (F.Code) then
         Fail (C, Ev, Seg_Path, C.Gen, Index, Failures.Failure'(F with delta File_Offset => I64 (C.Off)));
      else
         Find_Record (Buf, C.Off, C.Salt, Inp.P, C.Q, Found, At_Pos);
         if Found then
            Fail
              (C,
               Ev,
               Seg_Path,
               C.Gen,
               Index,
               Failures.Failure'
                 (Failures.Corruption (Failures.Record_Follows, Pos_Num (At_Pos)) with delta
                    File_Offset => I64 (C.Off)));
         else
            Finish_Segment (C, Inp, Segs, Buf'Length, Ev);
            C.Stopped := True;
            if Cuts then
               C.Cut := I64 (Off0);
            end if;
         end if;
      end if;
   end Scan_Step;

   procedure Rec_Body_Step
     (C    : in out Context;
      Inp  : Inputs;
      Segs : Seg_List;
      Buf  : Bytes;
      Info : Records.Body_Info;
      F    : Failures.Failure;
      Ev   : out Event)
   is
      pragma Unreferenced (Inp, Buf);
      Index : constant U64 := Segs (C.Lo + C.I).Index;
      Why   : Failures.Reason;
      Fa    : Failures.Failure;
   begin
      if F.Kind /= Failures.Ok then
         Fail (C, Ev, Seg_Path, C.Gen, Index, Failures.Failure'(F with delta File_Offset => I64 (C.Off)));
         return;
      end if;
      Why := Sequences.Check (C.Q, Info.Typ, Info.Seq, Info.Part, Info.Ends.Parts);
      if Why /= Failures.None then
         Fa := Failures.Corruption (Why);
         case Why is
            when Failures.Seq_Mismatch      =>
               Fa.Args := [Info.Seq, Sequences.First_Want (C.Q), 0, 0];

            when Failures.Part_Mismatch     =>
               Fa.Args := [Info.Part, C.Q.Part, 0, 0];

            when Failures.Base_End_Mismatch =>
               Fa.Args := [C.Q.Gen, 0, 0, 0];

            when others                     =>
               null;
         end case;
         Fa.File_Offset := I64 (C.Off);
         Fail (C, Ev, Seg_Path, C.Gen, Index, Fa);
         return;
      end if;
      C.Q := Sequences.Advance (C.Q, Info.Typ, Info.Seq);
      C.St_Seq := Info.Seq;
      C.St_Seg := Index;
      C.St_End := C.Off + C.Pend_Len;
      C.St_Crc := C.Pend_Crc;
      C.Seg_Recs := C.Seg_Recs + 1;
      C.Total := C.Total + 1;
      Ev :=
        Event'
          (Null_Event with delta
             Kind      => Ev_Record,
             Seg       => Index,
             Pos       => C.Off,
             Frame_Len => C.Pend_Len,
             Body_Len  => C.Pend_Body,
             Typ       => Info.Typ,
             Seq       => Info.Seq,
             Part      => Info.Part,
             Ends      => Info.Ends,
             Crc       => C.Pend_Crc);
      C.Off := C.Off + C.Pend_Len;
      C.Phase := Ph_Scan;
   end Rec_Body_Step;

   --  checkFirstSegment: the version of segment 1 of the generation that was chosen, which is not read, stops here.
   procedure First_Read_Step
     (C : in out Context; Inp : Inputs; Segs : Seg_List; Buf : Bytes; Absent : Boolean; Ev : out Event)
   is
      pragma Unreferenced (Segs);
      H : Headers.Seg_Header;
      F : Failures.Failure := Failures.No_Failure;
   begin
      if not Absent then
         Headers.Parse_Seg_Header (Buf, Inp.P, C.Gen, 1, H, F);
         pragma Assert (if F.Kind = Failures.Ok then H.Gen = C.Gen);
      end if;
      if F.Kind = Failures.Version then
         Fail (C, Ev, Seg_Path, C.Gen, 1, F);
      else
         Ev :=
           Event'
             (Null_Event with delta
                Kind    => Ev_Done,
                Gen     => C.Gen,
                Seg     => C.Last_Seg,
                Pos     => C.Last_End,
                Records => C.Total,
                Cut     => C.Cut,
                Remove  => C.Remove,
                Ck      => C.Ck_Stat);
         C.Phase := Ph_Finished;
      end if;
   end First_Read_Step;

   procedure Next
     (C      : in out Context;
      Inp    : Inputs;
      Segs   : Seg_List;
      Buf    : Bytes;
      Absent : Boolean;
      Ev     : out Event)
   is
   begin
      Ev := Null_Event;
      case C.Phase is
         when Ph_Gen        =>
            Gen_Step (C, Inp, Segs, Buf'Length, Ev);

         when Ph_Ck_Read    =>
            Ck_Read_Step (C, Inp, Segs, Buf, Ev);

         when Ph_Ck_Lstat   =>
            Ck_Lstat_Step (C, Inp, Segs, Buf, Ev);

         when Ph_Seg_Read   =>
            Seg_Read_Step (C, Inp, Segs, Buf, Ev);

         when Ph_Scan       =>
            Scan_Step (C, Inp, Segs, Buf, Ev);

         when Ph_Next_Seg   =>
            Next_Seg_Step (C, Inp, Segs, Buf'Length, Ev);

         when Ph_First_Read =>
            First_Read_Step (C, Inp, Segs, Buf, Absent, Ev);

         when others        =>
            null;
      end case;
   end Next;

   procedure Next_Body
     (C    : in out Context;
      Inp  : Inputs;
      Segs : Seg_List;
      Buf  : Bytes;
      Info : Records.Body_Info;
      F    : Failures.Failure;
      Ev   : out Event)
   is
   begin
      if C.Phase = Ph_Ck_Body then
         Ck_Body_Step (C, Inp, Segs, Buf'Length, Info, F, Ev);
      else
         Rec_Body_Step (C, Inp, Segs, Buf, Info, F, Ev);
      end if;
   end Next_Body;
end Core.Decisions;
