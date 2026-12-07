with Core.Varint;

package body Core.Records with SPARK_Mode is
   use Core.Ranges;

   subtype Count is Varint.Count;

   procedure Put_Start (B : in out Bytes; Pos : Offset; Typ : Byte; Seq : U64) is
   begin
      B (Pos) := Typ;
      Put64 (B, Pos + 1, Seq);
   end Put_Start;

   procedure Lemma_Start_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
   begin
      Lemma_One (A, AP, B, BP);
      Lemma_Same64 (A, AP + 1, B, BP + 1);
      Lemma_Same_Rel (A, AP + 1, B, BP + 1, 8);
      Lemma_Join (A, AP, B, BP, 1, 8);
   end Lemma_Start_Unique;

   procedure Put_Base_End (B : in out Bytes; Pos : Offset; E : Counts; N : out Offset) is
      P2, P3, P4, P5 : Offset;
      U1, U2, U3     : Count;
      U4, U5         : Count;
   begin
      Varint.Put (B, Pos, E.Parts, U1);
      P2 := Pos + U1;
      Varint.Put (B, P2, E.Keys, U2);
      P3 := P2 + U2;
      Varint.Put (B, P3, E.Objects, U3);
      P4 := P3 + U3;
      Varint.Put (B, P4, E.Events, U4);
      P5 := P4 + U4;
      Varint.Put (B, P5, E.Next_Event, U5);
      N := P5 + U5 - Pos;
      pragma Assert (Varint.Encodes (B, Pos, E.Parts));
      pragma Assert (Varint.Encodes (B, P2, E.Keys));
      pragma Assert (Varint.Encodes (B, P3, E.Objects));
      pragma Assert (Varint.Encodes (B, P4, E.Events));
      pragma Assert (Varint.Encodes (B, P5, E.Next_Event));
      Lemma_Uv_Complete (B, Pos, E.Parts);
      Lemma_Uv_Complete (B, P2, E.Keys);
      Lemma_Uv_Complete (B, P3, E.Objects);
      Lemma_Uv_Complete (B, P4, E.Events);
      Lemma_Uv_Complete (B, P5, E.Next_Event);
   end Put_Base_End;

   procedure Lemma_Be_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      A2 : constant Offset := Be_P2 (A, AP);
      A3 : constant Offset := Be_P3 (A, AP);
      A4 : constant Offset := Be_P4 (A, AP);
      A5 : constant Offset := Be_P5 (A, AP);
      B2 : constant Offset := Be_P2 (B, BP);
      B3 : constant Offset := Be_P3 (B, BP);
      B4 : constant Offset := Be_P4 (B, BP);
      B5 : constant Offset := Be_P5 (B, BP);
   begin
      Lemma_Uv_Same (A, AP, B, BP);
      Lemma_Uv_Same (A, A2, B, B2);
      Lemma_Uv_Same (A, A3, B, B3);
      Lemma_Uv_Same (A, A4, B, B4);
      Lemma_Uv_Same (A, A5, B, B5);
      Lemma_Join (A, AP, B, BP, Uv_Len (A, AP), Uv_Len (A, A2));
      Lemma_Join (A, AP, B, BP, Uv_Len (A, AP) + Uv_Len (A, A2), Uv_Len (A, A3));
      Lemma_Join (A, AP, B, BP, Uv_Len (A, AP) + Uv_Len (A, A2) + Uv_Len (A, A3), Uv_Len (A, A4));
      Lemma_Join
        (A, AP, B, BP, Uv_Len (A, AP) + Uv_Len (A, A2) + Uv_Len (A, A3) + Uv_Len (A, A4), Uv_Len (A, A5));
   end Lemma_Be_Unique;

   procedure Lemma_Be_Size (B : Bytes; P : Offset)
   with
     Ghost,
     Pre  => In_Buf (B, P) and then Be_Ok (B, P),
     Post => Counts_Size (Be_Of (B, P)) = Be_Next (B, P) - P and then Counts_Size (Be_Of (B, P)) <= Max_Len;

   procedure Lemma_Be_Size (B : Bytes; P : Offset) is
   begin
      Lemma_Uv_Sound (B, P);
      Lemma_Uv_Sound (B, Be_P2 (B, P));
      Lemma_Uv_Sound (B, Be_P3 (B, P));
      Lemma_Uv_Sound (B, Be_P4 (B, P));
      Lemma_Uv_Sound (B, Be_P5 (B, P));
   end Lemma_Be_Size;

   procedure Lemma_Be_Reencode (B : Bytes; P : Offset) is
      C : constant Counts := Be_Of (B, P);
   begin
      Lemma_Be_Size (B, P);
      declare
         E : Bytes (0 .. Counts_Size (C) - 1) := [others => 0];
         N : Offset;
      begin
         Put_Base_End (E, 0, C, N);
         Lemma_Be_Unique (E, 0, B, P);
         pragma Assert (E'Length = Be_Next (B, P) - P and then Ranges.Same (E, 0, B, P, E'Length));
      end;
   end Lemma_Be_Reencode;

   procedure Read_Head (B : Bytes; Info : out Body_Info; F : out Failures.Failure) is
      Base                   : Offset;
      Typ                    : Byte;
      Seq                    : U64;
      V1, V2, V3, V4, V5, Cn : U64;
      P1, P2, P3, P4, P5     : Offset;
      Why                    : Failures.Reason;
   begin
      Info := Null_Info;
      F := Failures.No_Failure;
      if B'Length < Min_Body then
         F := Failures.Corruption (Failures.Truncated_Body);
         return;
      end if;
      Base := B'First;
      Typ := B (Base);
      Seq := Get64 (B, Base + 1);
      case Typ is
         when Typ_Commit   =>
            Read_Uv (B, Base + Min_Body, Failures.Truncated_Op, Cn, P1, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Info := (Typ => Typ_Commit, Seq => Seq, Part => 0, Ends => Null_Counts, Op_Count => Cn, Ops_First => P1);

         when Typ_Base     =>
            Read_Uv (B, Base + Min_Body, Failures.Truncated_Body, V1, P1, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, P1, Failures.Truncated_Op, Cn, P2, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Info := (Typ => Typ_Base, Seq => Seq, Part => V1, Ends => Null_Counts, Op_Count => Cn, Ops_First => P2);

         when Typ_Base_End =>
            Read_Uv (B, Base + Min_Body, Failures.Truncated_Body, V1, P1, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, P1, Failures.Truncated_Body, V2, P2, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, P2, Failures.Truncated_Body, V3, P3, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, P3, Failures.Truncated_Body, V4, P4, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, P4, Failures.Truncated_Body, V5, P5, Why);
            if Why /= Failures.None then
               F := Failures.Corruption (Why);
               return;
            end if;
            if P5 /= B'Last + 1 then
               F := Failures.Corruption (Failures.Trailing_Bytes);
               return;
            end if;
            Info :=
              (Typ       => Typ_Base_End,
               Seq       => Seq,
               Part      => 0,
               Ends      => (Parts => V1, Keys => V2, Objects => V3, Events => V4, Next_Event => V5),
               Op_Count  => 0,
               Ops_First => B'Last + 1);

         when others       =>
            F := Failures.Corruption (Failures.Unknown_Record_Type, U64 (Typ));
      end case;
   end Read_Head;

   procedure Parse_Body (B : Bytes; Info : out Body_Info; F : out Failures.Failure) is
      Left : U64;
      P    : Offset;
      O    : Op;
      Next : Offset;
      Why  : Failures.Reason;
      A1   : U64;
   begin
      Read_Head (B, Info, F);
      if F.Kind /= Failures.Ok or else Info.Typ = Typ_Base_End then
         return;
      end if;
      Left := Info.Op_Count;
      P := Info.Ops_First;
      while Left > 0 loop
         pragma Loop_Invariant (In_Buf (B, P));
         pragma Loop_Invariant (Walk (B, P, Left) = Walk (B, Info.Ops_First, Info.Op_Count));
         pragma Loop_Variant (Decreases => Left);
         Read_Op (B, P, O, Next, Why, A1);
         if Why /= Failures.None then
            Info := Null_Info;
            F := Failures.Corruption (Why, A1);
            return;
         end if;
         pragma Assert (Op_Valid (O));
         P := Next;
         Left := Left - 1;
      end loop;
      if P /= B'Last + 1 then
         Info := Null_Info;
         F := Failures.Corruption (Failures.Trailing_Bytes);
      end if;
   end Parse_Body;

   procedure Ops_Begin (B : Bytes; C : out Ops_Cursor; Info : out Body_Info; F : out Failures.Failure) is
   begin
      C := Null_Cursor;
      Read_Head (B, Info, F);
      if F.Kind /= Failures.Ok then
         return;
      end if;
      C := (Pos => Info.Ops_First, Left => Info.Op_Count, Len => B'Length, Check => Cursor_Check (B'Length));
      if C.Left = 0 and then C.Pos /= B'Last + 1 then
         C := Null_Cursor;
         Info := Null_Info;
         F := Failures.Corruption (Failures.Trailing_Bytes);
      end if;
   end Ops_Begin;

   procedure Ops_Next (B : Bytes; C : in out Ops_Cursor; O : out Op; F : out Failures.Failure) is
      Next : Offset;
      Why  : Failures.Reason;
      A1   : U64;
   begin
      F := Failures.No_Failure;
      Read_Op (B, C.Pos, O, Next, Why, A1);
      if Why /= Failures.None then
         F := Failures.Corruption (Why, A1);
         return;
      end if;
      if C.Left = 1 and then Next /= B'Last + 1 then
         O := Null_Op;
         F := Failures.Corruption (Failures.Trailing_Bytes);
         return;
      end if;
      C.Pos := Next;
      C.Left := C.Left - 1;
   end Ops_Next;

   procedure Lemma_Index_Round (V : U64) is
   begin
      null;
   end Lemma_Index_Round;

   procedure Lemma_Index_Order (V : U64; I : Offset) is
   begin
      null;
   end Lemma_Index_Order;

   procedure Lemma_Index_Big (V : U64) is
   begin
      null;
   end Lemma_Index_Big;

   procedure Lemma_Written_Put (B : Bytes; P : Offset; D : Desc_Array; N : U64; I : Offset; X : Desc) is
      pragma Unreferenced (B, P, D, X);
   begin
      Lemma_Index_Order (N, I);
   end Lemma_Written_Put;

   procedure Lemma_Written_Skip_Idx (B : Bytes; P : Offset; D : Desc_Array; N : U64; I : Offset) is
      pragma Unreferenced (B, P, D);
   begin
      Lemma_Index_Order (N, I);
   end Lemma_Written_Skip_Idx;

   procedure Lemma_Written_Skip_Big (B : Bytes; P : Offset; D : Desc_Array; N : U64) is
      pragma Unreferenced (B, P, D);
   begin
      Lemma_Index_Big (N);
   end Lemma_Written_Skip_Big;

   procedure Parse_Ops
     (B : Bytes; Info : out Body_Info; F : out Failures.Failure; D : in out Desc_Array; Count : out U64)
   is
      Left : U64;
      Done : U64;
      P    : Offset;
      O    : Op;
      Next : Offset;
      Why  : Failures.Reason;
      A1   : U64;

      --  Puts the descriptor of the op with the number Done in D, if D has room for it.
      procedure Store (First : Offset; Done : U64; X : Desc)
      with
        Pre  =>
          D'First = 0
          and then D'Last < Max_Descs
          and then In_Buf (B, First)
          and then Done < U64'Last
          and then Written (B, First, D, Done)
          and then X = Nth_Desc (B, First, Done),
        Post => Written (B, First, D, Done + 1);

      procedure Store (First : Offset; Done : U64; X : Desc) is
      begin
         if Done < Max_Descs then
            Lemma_Index_Round (Done);
            declare
               Idx : constant Offset := Offset (Done);
            begin
               if Idx <= D'Last then
                  Lemma_Written_Put (B, First, D, Done, Idx, X);
                  D (Idx) := X;
               else
                  Lemma_Written_Skip_Idx (B, First, D, Done, Idx);
               end if;
            end;
         else
            Lemma_Written_Skip_Big (B, First, D, Done);
         end if;
      end Store;
   begin
      Count := 0;
      Read_Head (B, Info, F);
      if F.Kind /= Failures.Ok or else Info.Typ = Typ_Base_End then
         return;
      end if;
      Left := Info.Op_Count;
      Done := 0;
      P := Info.Ops_First;
      while Left > 0 loop
         pragma Loop_Invariant (Has_Start (B) and then Head_Ok (B) and then Info = Info_Of (B));
         pragma Loop_Invariant (In_Buf (B, Info.Ops_First) and then Info.Typ /= Typ_Base_End);
         pragma Loop_Invariant (In_Buf (B, P));
         pragma Loop_Invariant (Left <= Info.Op_Count and then Done = Info.Op_Count - Left);
         pragma Loop_Invariant (Walk (B, P, Left) = Walk (B, Info.Ops_First, Info.Op_Count));
         pragma Loop_Invariant (P = Nth_Pos (B, Info.Ops_First, Done));
         pragma Loop_Invariant (Written (B, Info.Ops_First, D, Done));
         pragma Loop_Variant (Decreases => Left);
         Read_Op (B, P, O, Next, Why, A1);
         if Why /= Failures.None then
            pragma Assert (not Body_Ok (B));
            Count := 0;
            Info := Null_Info;
            F := Failures.Corruption (Why, A1);
            return;
         end if;
         pragma Assert (Op_Valid (O));
         pragma Assert (Nth_Pos (B, Info.Ops_First, Done + 1) = Next);
         pragma Assert (Nth_Ok (B, Info.Ops_First, Done));
         pragma Assert (Desc_Of (O, P) = Nth_Desc (B, Info.Ops_First, Done));
         Store (Info.Ops_First, Done, Desc_Of (O, P));
         P := Next;
         Left := Left - 1;
         Done := Done + 1;
      end loop;
      if P /= B'Last + 1 then
         pragma Assert (not Body_Ok (B));
         Count := 0;
         Info := Null_Info;
         F := Failures.Corruption (Failures.Trailing_Bytes);
         return;
      end if;
      pragma Assert (Body_Ok (B));
      pragma Assert (Done = Info.Op_Count);
      Count := Info.Op_Count;
   end Parse_Ops;
end Core.Records;
