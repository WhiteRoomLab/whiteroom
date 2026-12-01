package body Core.Bodies with SPARK_Mode is
   use Core.Ranges;
   subtype Count is Varint.Count;

   ----------------------------------------------------------------------------------------------------------------
   --  The readers of one code each

   procedure Read_Put (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   with
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Put,
     Post =>
       (Why = Failures.None) = Put_Ok (B, Pos)
       and then (if Why = Failures.None
                 then
                   O = Put_Of (B, Pos)
                   and then Next = Put_Next (B, Pos)
                   and then Next > Pos
                   and then Next <= B'Last + 1
                 else O = Null_Op and then Next = Pos);

   procedure Read_Put (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   is
      T, K, V : Piece;
   begin
      O := Null_Op;
      Next := Pos;
      A1 := 0;
      Why := Failures.None;
      Read_Tbl (B, Pos + 1, Failures.Truncated_Op, T);
      if T.Why /= Failures.None then
         Why := T.Why;
         A1 := T.A1;
         return;
      end if;
      Read_Key (B, T.Next, Failures.Truncated_Op, K);
      if K.Why /= Failures.None then
         Why := K.Why;
         A1 := K.A1;
         return;
      end if;
      Read_Val (B, K.Next, Failures.Truncated_Op, V);
      if V.Why /= Failures.None then
         Why := V.Why;
         A1 := V.A1;
         return;
      end if;
      O :=
        (Code      => Code_Put,
         Table     => U32 (T.V),
         Key_Len   => K.Len,
         Value_Len => V.Len,
         Size      => 0,
         Number    => 0,
         Seq       => 0);
      Next := V.Next;
   end Read_Put;

   procedure Read_Del (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   with
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Delete,
     Post =>
       (Why = Failures.None) = Del_Ok (B, Pos)
       and then (if Why = Failures.None
                 then
                   O = Del_Of (B, Pos)
                   and then Next = Del_Next (B, Pos)
                   and then Next > Pos
                   and then Next <= B'Last + 1
                 else O = Null_Op and then Next = Pos);

   procedure Read_Del (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   is
      T, K : Piece;
   begin
      O := Null_Op;
      Next := Pos;
      A1 := 0;
      Why := Failures.None;
      Read_Tbl (B, Pos + 1, Failures.Truncated_Op, T);
      if T.Why /= Failures.None then
         Why := T.Why;
         A1 := T.A1;
         return;
      end if;
      Read_Key (B, T.Next, Failures.Truncated_Op, K);
      if K.Why /= Failures.None then
         Why := K.Why;
         A1 := K.A1;
         return;
      end if;
      O :=
        (Code      => Code_Delete,
         Table     => U32 (T.V),
         Key_Len   => K.Len,
         Value_Len => 0,
         Size      => 0,
         Number    => 0,
         Seq       => 0);
      Next := K.Next;
   end Read_Del;

   procedure Read_Inl (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   with
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Inline,
     Post =>
       (Why = Failures.None) = Inl_Ok (B, Pos)
       and then (if Why = Failures.None
                 then
                   O = Inl_Of (B, Pos)
                   and then Next = Inl_Next (B, Pos)
                   and then Next > Pos
                   and then Next <= B'Last + 1
                 else O = Null_Op and then Next = Pos);

   procedure Read_Inl (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   is
      V : Piece;
   begin
      O := Null_Op;
      Next := Pos;
      A1 := 0;
      Why := Failures.None;
      if B'Last + 1 - (Pos + 1) < Hash_Size then
         Why := Failures.Truncated_Op;
         return;
      end if;
      Read_Val (B, Pos + 1 + Hash_Size, Failures.Truncated_Op, V);
      if V.Why /= Failures.None then
         Why := V.Why;
         A1 := V.A1;
         return;
      end if;
      O :=
        (Code      => Code_Inline,
         Table     => 0,
         Key_Len   => 0,
         Value_Len => V.Len,
         Size      => 0,
         Number    => 0,
         Seq       => 0);
      Next := V.Next;
   end Read_Inl;

   procedure Read_Fil (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   with
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_File,
     Post =>
       (Why = Failures.None) = Fil_Ok (B, Pos)
       and then (if Why = Failures.None
                 then
                   O = Fil_Of (B, Pos)
                   and then Next = Fil_Next (B, Pos)
                   and then Next > Pos
                   and then Next <= B'Last + 1
                 else O = Null_Op and then Next = Pos);

   procedure Read_Fil (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   is
      S : Piece;
   begin
      O := Null_Op;
      Next := Pos;
      A1 := 0;
      Why := Failures.None;
      if B'Last + 1 - (Pos + 1) < Hash_Size then
         Why := Failures.Truncated_Op;
         return;
      end if;
      Read_Siz (B, Pos + 1 + Hash_Size, Failures.Truncated_Op, S);
      if S.Why /= Failures.None then
         Why := S.Why;
         A1 := S.A1;
         return;
      end if;
      O :=
        (Code      => Code_File,
         Table     => 0,
         Key_Len   => 0,
         Value_Len => 0,
         Size      => S.V,
         Number    => 0,
         Seq       => 0);
      Next := S.Next;
   end Read_Fil;

   procedure Read_Evt (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   with
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Event,
     Post =>
       (Why = Failures.None) = Evt_Ok (B, Pos)
       and then (if Why = Failures.None
                 then
                   O = Evt_Of (B, Pos)
                   and then Next = Evt_Next (B, Pos)
                   and then Next > Pos
                   and then Next <= B'Last + 1
                 else O = Null_Op and then Next = Pos);

   procedure Read_Evt (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   is
      Number, Seq : U64;
      N1, N2      : Offset;
      V           : Piece;
   begin
      O := Null_Op;
      Next := Pos;
      A1 := 0;
      Read_Uv (B, Pos + 1, Failures.Truncated_Op, Number, N1, Why);
      if Why /= Failures.None then
         return;
      end if;
      Read_Uv (B, N1, Failures.Truncated_Op, Seq, N2, Why);
      if Why /= Failures.None then
         return;
      end if;
      Read_Val (B, N2, Failures.Truncated_Op, V);
      if V.Why /= Failures.None then
         Why := V.Why;
         A1 := V.A1;
         return;
      end if;
      O :=
        (Code      => Code_Event,
         Table     => 0,
         Key_Len   => 0,
         Value_Len => V.Len,
         Size      => 0,
         Number    => Number,
         Seq       => Seq);
      Next := V.Next;
   end Read_Evt;

   procedure Read_Op (B : Bytes; Pos : Offset; O : out Op; Next : out Offset; Why : out Failures.Reason; A1 : out U64)
   is
   begin
      O := Null_Op;
      Next := Pos;
      A1 := 0;
      Why := Failures.Truncated_Op;
      if Pos > B'Last then
         return;
      end if;
      case B (Pos) is
         when Code_Put    =>
            Read_Put (B, Pos, O, Next, Why, A1);

         when Code_Delete =>
            Read_Del (B, Pos, O, Next, Why, A1);

         when Code_Inline =>
            Read_Inl (B, Pos, O, Next, Why, A1);

         when Code_File   =>
            Read_Fil (B, Pos, O, Next, Why, A1);

         when Code_Event  =>
            Read_Evt (B, Pos, O, Next, Why, A1);

         when others      =>
            Why := Failures.Unknown_Op;
            A1 := U64 (B (Pos));
      end case;
   end Read_Op;

   ----------------------------------------------------------------------------------------------------------------
   --  The encoders of one code each

   procedure Put_Put
     (B        : in out Bytes;
      Pos      : Offset;
      O        : Op;
      Key      : Bytes;
      Key_From : Offset;
      Value    : Bytes;
      Value_At : Offset;
      N        : out Offset)
   is
      P1, P2, P3, P4, P5 : Offset;
      U1, U2, U3         : Count;
   begin
      B (Pos) := Code_Put;
      P1 := Pos + 1;
      Varint.Put (B, P1, U64 (O.Table), U1);
      P2 := P1 + U1;
      Varint.Put (B, P2, U64 (O.Key_Len), U2);
      P3 := P2 + U2;
      if O.Key_Len > 0 then
         B (P3 .. P3 + O.Key_Len - 1) := Key (Key_From .. Key_From + O.Key_Len - 1);
      end if;
      P4 := P3 + O.Key_Len;
      B (P4) := 0;
      Varint.Put (B, P4 + 1, U64 (O.Value_Len), U3);
      P5 := P4 + 1 + U3;
      if O.Value_Len > 0 then
         B (P5 .. P5 + O.Value_Len - 1) := Value (Value_At .. Value_At + O.Value_Len - 1);
      end if;
      N := P5 + O.Value_Len - Pos;
      pragma Assert (Varint.Encodes (B, P1, U64 (O.Table)));
      pragma Assert (Varint.Encodes (B, P2, U64 (O.Key_Len)));
      pragma Assert (B (P4) = 0);
      pragma Assert (Varint.Encodes (B, P4 + 1, U64 (O.Value_Len)));
      Lemma_Tbl_Complete (B, P1, O.Table);
      Lemma_Key_Complete (B, P2, O.Key_Len);
      Lemma_Val_Complete (B, P4, O.Value_Len);
   end Put_Put;

   procedure Put_Del
     (B : in out Bytes; Pos : Offset; O : Op; Key : Bytes; Key_From : Offset; N : out Offset)
   is
      P1, P2, P3 : Offset;
      U1, U2     : Count;
   begin
      B (Pos) := Code_Delete;
      P1 := Pos + 1;
      Varint.Put (B, P1, U64 (O.Table), U1);
      P2 := P1 + U1;
      Varint.Put (B, P2, U64 (O.Key_Len), U2);
      P3 := P2 + U2;
      if O.Key_Len > 0 then
         B (P3 .. P3 + O.Key_Len - 1) := Key (Key_From .. Key_From + O.Key_Len - 1);
      end if;
      N := P3 + O.Key_Len - Pos;
      pragma Assert (Varint.Encodes (B, P1, U64 (O.Table)));
      pragma Assert (Varint.Encodes (B, P2, U64 (O.Key_Len)));
      Lemma_Tbl_Complete (B, P1, O.Table);
      Lemma_Key_Complete (B, P2, O.Key_Len);
   end Put_Del;

   procedure Put_Inl
     (B        : in out Bytes;
      Pos      : Offset;
      O        : Op;
      Value    : Bytes;
      Value_At : Offset;
      Hash     : Bytes;
      Hash_At  : Offset;
      N        : out Offset)
   is
      P1, P2, P3 : Offset;
      U1         : Count;
   begin
      B (Pos) := Code_Inline;
      P1 := Pos + 1;
      B (P1 .. P1 + Hash_Size - 1) := Hash (Hash_At .. Hash_At + Hash_Size - 1);
      P2 := P1 + Hash_Size;
      B (P2) := 0;
      Varint.Put (B, P2 + 1, U64 (O.Value_Len), U1);
      P3 := P2 + 1 + U1;
      if O.Value_Len > 0 then
         B (P3 .. P3 + O.Value_Len - 1) := Value (Value_At .. Value_At + O.Value_Len - 1);
      end if;
      N := P3 + O.Value_Len - Pos;
      pragma Assert (B (P2) = 0);
      pragma Assert (Varint.Encodes (B, P2 + 1, U64 (O.Value_Len)));
      Lemma_Val_Complete (B, P2, O.Value_Len);
      Lemma_Same_Rel (B, Pos + 1, Hash, Hash_At, Hash_Size);
   end Put_Inl;

   procedure Put_Fil
     (B : in out Bytes; Pos : Offset; O : Op; Hash : Bytes; Hash_At : Offset; N : out Offset)
   is
      P1, P2 : Offset;
      U1     : Count;
   begin
      B (Pos) := Code_File;
      P1 := Pos + 1;
      B (P1 .. P1 + Hash_Size - 1) := Hash (Hash_At .. Hash_At + Hash_Size - 1);
      P2 := P1 + Hash_Size;
      Varint.Put (B, P2, O.Size, U1);
      N := P2 + U1 - Pos;
      pragma Assert (Varint.Encodes (B, P2, O.Size));
      Lemma_Siz_Complete (B, P2, O.Size);
   end Put_Fil;

   procedure Put_Evt
     (B : in out Bytes; Pos : Offset; O : Op; Value : Bytes; Value_At : Offset; N : out Offset)
   is
      P1, P2, P3, P4 : Offset;
      U1, U2, U3     : Count;
   begin
      B (Pos) := Code_Event;
      P1 := Pos + 1;
      Varint.Put (B, P1, O.Number, U1);
      P2 := P1 + U1;
      Varint.Put (B, P2, O.Seq, U2);
      P3 := P2 + U2;
      B (P3) := 0;
      Varint.Put (B, P3 + 1, U64 (O.Value_Len), U3);
      P4 := P3 + 1 + U3;
      if O.Value_Len > 0 then
         B (P4 .. P4 + O.Value_Len - 1) := Value (Value_At .. Value_At + O.Value_Len - 1);
      end if;
      N := P4 + O.Value_Len - Pos;
      pragma Assert (Varint.Encodes (B, P1, O.Number));
      pragma Assert (Varint.Encodes (B, P2, O.Seq));
      pragma Assert (B (P3) = 0);
      pragma Assert (Varint.Encodes (B, P3 + 1, U64 (O.Value_Len)));
      Lemma_Uv_Complete (B, P1, O.Number);
      Lemma_Uv_Complete (B, P2, O.Seq);
      Lemma_Val_Complete (B, P3, O.Value_Len);
   end Put_Evt;

   procedure Put_Op (B : in out Bytes; Pos : Offset; O : Op; Key, Value, Hash : Bytes; N : out Offset) is
   begin
      case O.Code is
         when Code_Put    =>
            Put_Put (B, Pos, O, Key, Key'First, Value, Value'First, N);

         when Code_Delete =>
            Put_Del (B, Pos, O, Key, Key'First, N);

         when Code_Inline =>
            Put_Inl (B, Pos, O, Value, Value'First, Hash, Hash'First, N);

         when Code_File   =>
            Put_Fil (B, Pos, O, Hash, Hash'First, N);

         when others      =>
            Put_Evt (B, Pos, O, Value, Value'First, N);
      end case;
   end Put_Op;

   procedure Lemma_Op_Round_Trip (O : Op; Key, Value, Hash : Bytes) is
      E    : Bytes (0 .. Op_Size (O) - 1) := [others => 0];
      N    : Offset;
      R    : Op;
      Next : Offset;
      Why  : Failures.Reason;
      A1   : U64;
   begin
      Put_Op (E, 0, O, Key, Value, Hash, N);
      Read_Op (E, 0, R, Next, Why, A1);
      pragma Assert (Why = Failures.None);
      pragma Assert (R = O);
      pragma Assert (Next = N);
   end Lemma_Op_Round_Trip;

   --  The lemmas of the codes one by one: the pieces that are the same are the same bytes, and the stretches join.

   procedure Unique_Put (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  => Unique_Pre (A, AP, B, BP) and then A (AP) = Code_Put,
     Post => Unique_Post (A, AP, B, BP);

   procedure Unique_Put (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      KA : constant Offset := Key_At (A, AP);
      KB : constant Offset := Key_At (B, BP);
      VA : constant Offset := Put_Val_At (A, AP);
      VB : constant Offset := Put_Val_At (B, BP);
   begin
      pragma Assert (B (BP) = Code_Put);
      Lemma_One (A, AP, B, BP);
      pragma Assert (Uv_Val (A, AP + 1) = Uv_Val (B, BP + 1));
      Lemma_Uv_Same (A, AP + 1, B, BP + 1);
      Lemma_Key_Val (A, KA);
      Lemma_Key_Val (B, KB);
      Lemma_Uv_Same (A, KA, B, KB);
      Lemma_One (A, VA, B, VB);
      Lemma_Val_Val (A, VA);
      Lemma_Val_Val (B, VB);
      Lemma_Uv_Same (A, VA + 1, B, VB + 1);
      declare
         L1 : constant Offset := Uv_Len (A, AP + 1);
         L2 : constant Offset := Uv_Len (A, KA);
         L3 : constant Offset := Uv_Len (A, VA + 1);
         KL : constant Offset := Op_Of (A, AP).Key_Len;
         VL : constant Offset := Op_Of (A, AP).Value_Len;
      begin
         Lemma_Join (A, AP, B, BP, 1, L1);
         Lemma_Join (A, AP, B, BP, 1 + L1, L2);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2, KL);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2 + KL, 1);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2 + KL + 1, L3);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2 + KL + 1 + L3, VL);
      end;
   end Unique_Put;

   procedure Unique_Del (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  => Unique_Pre (A, AP, B, BP) and then A (AP) = Code_Delete,
     Post => Unique_Post (A, AP, B, BP);

   procedure Unique_Del (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      KA : constant Offset := Key_At (A, AP);
      KB : constant Offset := Key_At (B, BP);
   begin
      pragma Assert (B (BP) = Code_Delete);
      Lemma_One (A, AP, B, BP);
      pragma Assert (Uv_Val (A, AP + 1) = Uv_Val (B, BP + 1));
      Lemma_Uv_Same (A, AP + 1, B, BP + 1);
      Lemma_Key_Val (A, KA);
      Lemma_Key_Val (B, KB);
      Lemma_Uv_Same (A, KA, B, KB);
      declare
         L1 : constant Offset := Uv_Len (A, AP + 1);
         L2 : constant Offset := Uv_Len (A, KA);
         KL : constant Offset := Op_Of (A, AP).Key_Len;
      begin
         Lemma_Join (A, AP, B, BP, 1, L1);
         Lemma_Join (A, AP, B, BP, 1 + L1, L2);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2, KL);
      end;
   end Unique_Del;

   procedure Unique_Inl (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  => Unique_Pre (A, AP, B, BP) and then A (AP) = Code_Inline,
     Post => Unique_Post (A, AP, B, BP);

   procedure Unique_Inl (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      VA : constant Offset := Hash_End (AP);
      VB : constant Offset := Hash_End (BP);
   begin
      pragma Assert (B (BP) = Code_Inline);
      Lemma_One (A, AP, B, BP);
      Lemma_One (A, VA, B, VB);
      Lemma_Val_Val (A, VA);
      Lemma_Val_Val (B, VB);
      Lemma_Uv_Same (A, VA + 1, B, VB + 1);
      declare
         L3 : constant Offset := Uv_Len (A, VA + 1);
         VL : constant Offset := Op_Of (A, AP).Value_Len;
      begin
         Lemma_Join (A, AP, B, BP, 1, Hash_Size);
         Lemma_Join (A, AP, B, BP, 1 + Hash_Size, 1);
         Lemma_Join (A, AP, B, BP, 1 + Hash_Size + 1, L3);
         Lemma_Join (A, AP, B, BP, 1 + Hash_Size + 1 + L3, VL);
      end;
   end Unique_Inl;

   procedure Unique_Fil (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  => Unique_Pre (A, AP, B, BP) and then A (AP) = Code_File,
     Post => Unique_Post (A, AP, B, BP);

   procedure Unique_Fil (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
   begin
      pragma Assert (B (BP) = Code_File);
      Lemma_One (A, AP, B, BP);
      pragma Assert (Uv_Val (A, Hash_End (AP)) = Uv_Val (B, Hash_End (BP)));
      Lemma_Uv_Same (A, Hash_End (AP), B, Hash_End (BP));
      Lemma_Join (A, AP, B, BP, 1, Hash_Size);
      Lemma_Join (A, AP, B, BP, 1 + Hash_Size, Uv_Len (A, Hash_End (AP)));
   end Unique_Fil;

   procedure Unique_Evt (A : Bytes; AP : Offset; B : Bytes; BP : Offset)
   with
     Ghost,
     Pre  => Unique_Pre (A, AP, B, BP) and then A (AP) = Code_Event,
     Post => Unique_Post (A, AP, B, BP);

   procedure Unique_Evt (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      SA : constant Offset := Evt_Seq_At (A, AP);
      SB : constant Offset := Evt_Seq_At (B, BP);
      VA : constant Offset := Evt_Val_At (A, AP);
      VB : constant Offset := Evt_Val_At (B, BP);
   begin
      pragma Assert (B (BP) = Code_Event);
      Lemma_One (A, AP, B, BP);
      Lemma_Uv_Same (A, AP + 1, B, BP + 1);
      Lemma_Uv_Same (A, SA, B, SB);
      Lemma_One (A, VA, B, VB);
      Lemma_Val_Val (A, VA);
      Lemma_Val_Val (B, VB);
      Lemma_Uv_Same (A, VA + 1, B, VB + 1);
      declare
         L1 : constant Offset := Uv_Len (A, AP + 1);
         L2 : constant Offset := Uv_Len (A, SA);
         L3 : constant Offset := Uv_Len (A, VA + 1);
         VL : constant Offset := Op_Of (A, AP).Value_Len;
      begin
         Lemma_Join (A, AP, B, BP, 1, L1);
         Lemma_Join (A, AP, B, BP, 1 + L1, L2);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2, 1);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2 + 1, L3);
         Lemma_Join (A, AP, B, BP, 1 + L1 + L2 + 1 + L3, VL);
      end;
   end Unique_Evt;

   procedure Lemma_Op_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
   begin
      case A (AP) is
         when Code_Put    =>
            Unique_Put (A, AP, B, BP);

         when Code_Delete =>
            Unique_Del (A, AP, B, BP);

         when Code_Inline =>
            Unique_Inl (A, AP, B, BP);

         when Code_File   =>
            Unique_Fil (A, AP, B, BP);

         when others      =>
            Unique_Evt (A, AP, B, BP);
      end case;
   end Lemma_Op_Unique;

   --  The length of the encoding of each code, from the lengths of the pieces: the lengths of the uvarints are those
   --  of their values (Lemma_Uv_Sound), and the lengths of the key and of the value are the numbers that they hold.

   procedure Size_Put (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Put and then Put_Ok (B, Pos),
     Post => Op_Size (Put_Of (B, Pos)) = Put_Next (B, Pos) - Pos;

   procedure Size_Put (B : Bytes; Pos : Offset) is
      KA : constant Offset := Key_At (B, Pos);
      VA : constant Offset := Put_Val_At (B, Pos);
   begin
      Lemma_Uv_Sound (B, Pos + 1);
      Lemma_Uv_Sound (B, KA);
      Lemma_Uv_Sound (B, VA + 1);
      Lemma_Key_Val (B, KA);
      Lemma_Val_Val (B, VA);
      pragma Assert (U64 (Put_Of (B, Pos).Table) = Uv_Val (B, Pos + 1));
      pragma Assert (Len_Of (U64 (Put_Of (B, Pos).Table)) = Uv_Len (B, Pos + 1));
      pragma Assert (Len_Of (U64 (Put_Of (B, Pos).Key_Len)) = Uv_Len (B, KA));
      pragma Assert (Len_Of (U64 (Put_Of (B, Pos).Value_Len)) = Uv_Len (B, VA + 1));
   end Size_Put;

   procedure Size_Del (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Delete and then Del_Ok (B, Pos),
     Post => Op_Size (Del_Of (B, Pos)) = Del_Next (B, Pos) - Pos;

   procedure Size_Del (B : Bytes; Pos : Offset) is
      KA : constant Offset := Key_At (B, Pos);
   begin
      Lemma_Uv_Sound (B, Pos + 1);
      Lemma_Uv_Sound (B, KA);
      Lemma_Key_Val (B, KA);
      pragma Assert (U64 (Del_Of (B, Pos).Table) = Uv_Val (B, Pos + 1));
      pragma Assert (Len_Of (U64 (Del_Of (B, Pos).Table)) = Uv_Len (B, Pos + 1));
      pragma Assert (Len_Of (U64 (Del_Of (B, Pos).Key_Len)) = Uv_Len (B, KA));
   end Size_Del;

   procedure Size_Inl (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Inline and then Inl_Ok (B, Pos),
     Post => Op_Size (Inl_Of (B, Pos)) = Inl_Next (B, Pos) - Pos;

   procedure Size_Inl (B : Bytes; Pos : Offset) is
      VA : constant Offset := Hash_End (Pos);
   begin
      Lemma_Uv_Sound (B, VA + 1);
      Lemma_Val_Val (B, VA);
      pragma Assert (Len_Of (U64 (Inl_Of (B, Pos).Value_Len)) = Uv_Len (B, VA + 1));
   end Size_Inl;

   procedure Size_Fil (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_File and then Fil_Ok (B, Pos),
     Post => Op_Size (Fil_Of (B, Pos)) = Fil_Next (B, Pos) - Pos;

   procedure Size_Fil (B : Bytes; Pos : Offset) is
   begin
      Lemma_Uv_Sound (B, Hash_End (Pos));
   end Size_Fil;

   procedure Size_Evt (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre  => Can_Read (B, Pos) and then B (Pos) = Code_Event and then Evt_Ok (B, Pos),
     Post => Op_Size (Evt_Of (B, Pos)) = Evt_Next (B, Pos) - Pos;

   procedure Size_Evt (B : Bytes; Pos : Offset) is
      SA : constant Offset := Evt_Seq_At (B, Pos);
      VA : constant Offset := Evt_Val_At (B, Pos);
   begin
      Lemma_Uv_Sound (B, Pos + 1);
      Lemma_Uv_Sound (B, SA);
      Lemma_Uv_Sound (B, VA + 1);
      Lemma_Val_Val (B, VA);
      pragma Assert (Len_Of (Evt_Of (B, Pos).Number) = Uv_Len (B, Pos + 1));
      pragma Assert (Len_Of (Evt_Of (B, Pos).Seq) = Uv_Len (B, SA));
      pragma Assert (Len_Of (U64 (Evt_Of (B, Pos).Value_Len)) = Uv_Len (B, VA + 1));
   end Size_Evt;

   procedure Lemma_Op_Size (B : Bytes; Pos : Offset) is
   begin
      case B (Pos) is
         when Code_Put    =>
            Size_Put (B, Pos);

         when Code_Delete =>
            Size_Del (B, Pos);

         when Code_Inline =>
            Size_Inl (B, Pos);

         when Code_File   =>
            Size_Fil (B, Pos);

         when others      =>
            Size_Evt (B, Pos);
      end case;
   end Lemma_Op_Size;

   --  An op that is read is written again as the bytes it was read from, code by code. A writer is given the key, the
   --  value and the hash that are in B; what it writes is read as the same op, and has the same bytes of them. The
   --  pieces are parameters, so that the provers have little to look at.

   procedure Enc_Put (E : in out Bytes; B : Bytes; KO, VO : Offset; O : Op; N : out Offset)
   with
     Ghost,
     Pre  =>
       E'First = 0
       and then E'Last < Max_Len
       and then B'Last < Max_Len
       and then O.Code = Code_Put
       and then Op_Valid (O)
       and then E'Last >= Op_Size (O) - 1

       and then KO >= B'First
       and then VO >= B'First
       and then KO + O.Key_Len <= B'Last + 1
       and then VO + O.Value_Len <= B'Last + 1,
     Post =>
       N = Op_Size (O)
       and then Op_Ok (E, 0)
       and then Op_Of (E, 0) = O
       and then Op_Next (E, 0) = N
       and then Op_Key_Off (E, 0) = 0 + Key_Rel (O)
       and then Op_Value_Off (E, 0) = 0 + Value_Rel (O)
       and then Ranges.Same (E, 0 + Key_Rel (O), B, KO, O.Key_Len)
       and then Ranges.Same (E, 0 + Value_Rel (O), B, VO, O.Value_Len);

   procedure Enc_Put (E : in out Bytes; B : Bytes; KO, VO : Offset; O : Op; N : out Offset) is
   begin
      Put_Put (E, 0, O, B, KO, B, VO, N);
      Lemma_Same_Rel (E, 0 + Key_Rel (O), B, KO, O.Key_Len);
      Lemma_Same_Rel (E, 0 + Value_Rel (O), B, VO, O.Value_Len);
   end Enc_Put;

   procedure Enc_Del (E : in out Bytes; B : Bytes; KO : Offset; O : Op; N : out Offset)
   with
     Ghost,
     Pre  =>
       E'First = 0
       and then E'Last < Max_Len
       and then B'Last < Max_Len
       and then O.Code = Code_Delete
       and then Op_Valid (O)
       and then E'Last >= Op_Size (O) - 1

       and then KO >= B'First
       and then KO + O.Key_Len <= B'Last + 1,
     Post =>
       N = Op_Size (O)
       and then Op_Ok (E, 0)
       and then Op_Of (E, 0) = O
       and then Op_Next (E, 0) = N
       and then Op_Key_Off (E, 0) = 0 + Key_Rel (O)
       and then Ranges.Same (E, 0 + Key_Rel (O), B, KO, O.Key_Len);

   procedure Enc_Del (E : in out Bytes; B : Bytes; KO : Offset; O : Op; N : out Offset) is
   begin
      Put_Del (E, 0, O, B, KO, N);
      Lemma_Same_Rel (E, 0 + Key_Rel (O), B, KO, O.Key_Len);
   end Enc_Del;

   procedure Enc_Inl (E : in out Bytes; B : Bytes; VO, HO : Offset; O : Op; N : out Offset)
   with
     Ghost,
     Pre  =>
       E'First = 0
       and then E'Last < Max_Len
       and then B'Last < Max_Len
       and then O.Code = Code_Inline
       and then Op_Valid (O)
       and then E'Last >= Op_Size (O) - 1

       and then VO >= B'First
       and then VO + O.Value_Len <= B'Last + 1
       and then HO >= B'First
       and then HO + Hash_Size <= B'Last + 1,
     Post =>
       N = Op_Size (O)
       and then Op_Ok (E, 0)
       and then Op_Of (E, 0) = O
       and then Op_Next (E, 0) = N
       and then Op_Value_Off (E, 0) = 0 + Value_Rel (O)
       and then Ranges.Same (E, 0 + Value_Rel (O), B, VO, O.Value_Len)
       and then Ranges.Same (E, 0 + 1, B, HO, Hash_Size);

   procedure Enc_Inl (E : in out Bytes; B : Bytes; VO, HO : Offset; O : Op; N : out Offset) is
   begin
      Put_Inl (E, 0, O, B, VO, B, HO, N);
      Lemma_Same_Rel (E, 0 + Value_Rel (O), B, VO, O.Value_Len);
   end Enc_Inl;

   procedure Enc_Fil (E : in out Bytes; B : Bytes; HO : Offset; O : Op; N : out Offset)
   with
     Ghost,
     Pre  =>
       E'First = 0
       and then E'Last < Max_Len
       and then B'Last < Max_Len
       and then O.Code = Code_File
       and then Op_Valid (O)
       and then E'Last >= Op_Size (O) - 1

       and then HO >= B'First
       and then HO + Hash_Size <= B'Last + 1,
     Post =>
       N = Op_Size (O)
       and then Op_Ok (E, 0)
       and then Op_Of (E, 0) = O
       and then Op_Next (E, 0) = N
       and then Ranges.Same (E, 0 + 1, B, HO, Hash_Size);

   procedure Enc_Fil (E : in out Bytes; B : Bytes; HO : Offset; O : Op; N : out Offset) is
   begin
      Put_Fil (E, 0, O, B, HO, N);
      Lemma_Same_Rel (E, 0 + 1, B, HO, Hash_Size);
   end Enc_Fil;

   procedure Enc_Evt (E : in out Bytes; B : Bytes; VO : Offset; O : Op; N : out Offset)
   with
     Ghost,
     Pre  =>
       E'First = 0
       and then E'Last < Max_Len
       and then B'Last < Max_Len
       and then O.Code = Code_Event
       and then Op_Valid (O)
       and then E'Last >= Op_Size (O) - 1

       and then VO >= B'First
       and then VO + O.Value_Len <= B'Last + 1,
     Post =>
       N = Op_Size (O)
       and then Op_Ok (E, 0)
       and then Op_Of (E, 0) = O
       and then Op_Next (E, 0) = N
       and then Op_Value_Off (E, 0) = 0 + Value_Rel (O)
       and then Ranges.Same (E, 0 + Value_Rel (O), B, VO, O.Value_Len);

   procedure Enc_Evt (E : in out Bytes; B : Bytes; VO : Offset; O : Op; N : out Offset) is
   begin
      Put_Evt (E, 0, O, B, VO, N);
      Lemma_Same_Rel (E, 0 + Value_Rel (O), B, VO, O.Value_Len);
   end Enc_Evt;

   procedure Re_Put (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre =>
       Can_Read (B, Pos)
       and then B (Pos) = Code_Put
       and then Op_Ok (B, Pos)
       and then Op_Size (Op_Of (B, Pos)) <= Max_Len;

   procedure Re_Put (B : Bytes; Pos : Offset) is
      O : constant Op := Op_Of (B, Pos);
      E : Bytes (0 .. Op_Size (O) - 1) := [others => 0];
      N : Offset;
   begin
      Enc_Put (E, B, Op_Key_Off (B, Pos), Op_Value_Off (B, Pos), O, N);
      Lemma_Op_Unique (E, 0, B, Pos);
      pragma Assert (E'Length = Op_Next (B, Pos) - Pos and then Ranges.Same (E, 0, B, Pos, E'Length));
   end Re_Put;

   procedure Re_Del (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre =>
       Can_Read (B, Pos)
       and then B (Pos) = Code_Delete
       and then Op_Ok (B, Pos)
       and then Op_Size (Op_Of (B, Pos)) <= Max_Len;

   procedure Re_Del (B : Bytes; Pos : Offset) is
      O : constant Op := Op_Of (B, Pos);
      E : Bytes (0 .. Op_Size (O) - 1) := [others => 0];
      N : Offset;
   begin
      Enc_Del (E, B, Op_Key_Off (B, Pos), O, N);
      Lemma_Op_Unique (E, 0, B, Pos);
      pragma Assert (E'Length = Op_Next (B, Pos) - Pos and then Ranges.Same (E, 0, B, Pos, E'Length));
   end Re_Del;

   procedure Re_Inl (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre =>
       Can_Read (B, Pos)
       and then B (Pos) = Code_Inline
       and then Op_Ok (B, Pos)
       and then Op_Size (Op_Of (B, Pos)) <= Max_Len;

   procedure Re_Inl (B : Bytes; Pos : Offset) is
      O : constant Op := Op_Of (B, Pos);
      E : Bytes (0 .. Op_Size (O) - 1) := [others => 0];
      N : Offset;
   begin
      Enc_Inl (E, B, Op_Value_Off (B, Pos), Pos + 1, O, N);
      Lemma_Op_Unique (E, 0, B, Pos);
      pragma Assert (E'Length = Op_Next (B, Pos) - Pos and then Ranges.Same (E, 0, B, Pos, E'Length));
   end Re_Inl;

   procedure Re_Fil (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre =>
       Can_Read (B, Pos)
       and then B (Pos) = Code_File
       and then Op_Ok (B, Pos)
       and then Op_Size (Op_Of (B, Pos)) <= Max_Len;

   procedure Re_Fil (B : Bytes; Pos : Offset) is
      O : constant Op := Op_Of (B, Pos);
      E : Bytes (0 .. Op_Size (O) - 1) := [others => 0];
      N : Offset;
   begin
      Enc_Fil (E, B, Pos + 1, O, N);
      Lemma_Op_Unique (E, 0, B, Pos);
      pragma Assert (E'Length = Op_Next (B, Pos) - Pos and then Ranges.Same (E, 0, B, Pos, E'Length));
   end Re_Fil;

   procedure Re_Evt (B : Bytes; Pos : Offset)
   with
     Ghost,
     Pre =>
       Can_Read (B, Pos)
       and then B (Pos) = Code_Event
       and then Op_Ok (B, Pos)
       and then Op_Size (Op_Of (B, Pos)) <= Max_Len;

   procedure Re_Evt (B : Bytes; Pos : Offset) is
      O : constant Op := Op_Of (B, Pos);
      E : Bytes (0 .. Op_Size (O) - 1) := [others => 0];
      N : Offset;
   begin
      Enc_Evt (E, B, Op_Value_Off (B, Pos), O, N);
      Lemma_Op_Unique (E, 0, B, Pos);
      pragma Assert (E'Length = Op_Next (B, Pos) - Pos and then Ranges.Same (E, 0, B, Pos, E'Length));
   end Re_Evt;

   procedure Lemma_Op_Reencode (B : Bytes; Pos : Offset) is
   begin
      Lemma_Op_Size (B, Pos);
      case B (Pos) is
         when Code_Put    =>
            Re_Put (B, Pos);

         when Code_Delete =>
            Re_Del (B, Pos);

         when Code_Inline =>
            Re_Inl (B, Pos);

         when Code_File   =>
            Re_Fil (B, Pos);

         when others      =>
            Re_Evt (B, Pos);
      end case;
   end Lemma_Op_Reencode;
end Core.Bodies;
