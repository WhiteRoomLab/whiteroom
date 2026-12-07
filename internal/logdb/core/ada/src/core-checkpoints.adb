package body Core.Checkpoints with SPARK_Mode is
   use Core.Ranges;

   subtype Count is Varint.Count;

   ----------------------------------------------------------------------------------------------------------------
   --  Writers

   procedure Put_Head (B : in out Bytes; Pos : Offset; H : Head; N : out Offset) is
      P2, P3     : Offset;
      U1, U2, U3 : Count;
   begin
      Varint.Put (B, Pos, H.Next_Event, U1);
      P2 := Pos + U1;
      Varint.Put (B, P2, H.Events, U2);
      P3 := P2 + U2;
      Varint.Put (B, P3, H.Tables, U3);
      N := P3 + U3 - Pos;
      pragma Assert (Varint.Encodes (B, Pos, H.Next_Event));
      pragma Assert (Varint.Encodes (B, P2, H.Events));
      pragma Assert (Varint.Encodes (B, P3, H.Tables));
      Lemma_Uv_Complete (B, Pos, H.Next_Event);
      Lemma_Uv_Complete (B, P2, H.Events);
      Lemma_Uv_Complete (B, P3, H.Tables);
   end Put_Head;

   procedure Put_Th (B : in out Bytes; Pos : Offset; T : Table_Head; N : out Offset) is
      P2     : Offset;
      U1, U2 : Count;
   begin
      Varint.Put (B, Pos, U64 (T.Id), U1);
      P2 := Pos + U1;
      Varint.Put (B, P2, T.Count, U2);
      N := P2 + U2 - Pos;
      pragma Assert (Varint.Encodes (B, Pos, U64 (T.Id)));
      pragma Assert (Varint.Encodes (B, P2, T.Count));
      Lemma_Tbl_Complete (B, Pos, T.Id);
      Lemma_Uv_Complete (B, P2, T.Count);
   end Put_Th;

   procedure Put_En
     (B          : in out Bytes;
      Pos        : Offset;
      Key        : Bytes;
      Key_From   : Offset;
      Key_Len    : Offset;
      Value      : Bytes;
      Value_From : Offset;
      Val_Len    : Offset;
      N          : out Offset)
   is
      KL         : constant Offset := Key_Len;
      VL         : constant Offset := Val_Len;
      P2, P3, P4 : Offset;
      U1, U2     : Count;
   begin
      Varint.Put (B, Pos, U64 (KL), U1);
      P2 := Pos + U1;
      if KL > 0 then
         B (P2 .. P2 + KL - 1) := Key (Key_From .. Key_From + KL - 1);
      end if;
      P3 := P2 + KL;
      B (P3) := 0;
      Varint.Put (B, P3 + 1, U64 (VL), U2);
      P4 := P3 + 1 + U2;
      if VL > 0 then
         B (P4 .. P4 + VL - 1) := Value (Value_From .. Value_From + VL - 1);
      end if;
      N := P4 + VL - Pos;
      pragma Assert (Varint.Encodes (B, Pos, U64 (KL)));
      pragma Assert (B (P3) = 0);
      pragma Assert (Varint.Encodes (B, P3 + 1, U64 (VL)));
      Lemma_Key_Complete (B, Pos, KL);
      Lemma_Val_Complete (B, P3, VL);
   end Put_En;

   procedure Put_Obj
     (B : in out Bytes; Pos : Offset; Hash : Bytes; Hash_From : Offset; T : Tail; N : out Offset)
   is
      P1, P2, P3, P4 : Offset;
      U1, U2, U3     : Count;
   begin
      B (Pos .. Pos + Hash_Size - 1) := Hash (Hash_From .. Hash_From + Hash_Size - 1);
      P1 := Pos + Hash_Size;
      B (P1) := T.Placement;
      if T.Placement = Place_Inline then
         Varint.Put (B, P1 + 1, T.Seg, U1);
         P2 := P1 + 1 + U1;
         Varint.Put (B, P2, T.Off, U2);
         P3 := P2 + U2;
         Varint.Put (B, P3, T.Size, U3);
         N := P3 + U3 - Pos;
         pragma Assert (Varint.Encodes (B, P1 + 1, T.Seg));
         pragma Assert (Varint.Encodes (B, P2, T.Off));
         pragma Assert (Varint.Encodes (B, P3, T.Size));
         Lemma_Uv_Complete (B, P1 + 1, T.Seg);
         Lemma_Uv_Complete (B, P2, T.Off);
         Lemma_Uv_Complete (B, P3, T.Size);
      else
         Varint.Put (B, P1 + 1, T.Size, U1);
         P4 := P1 + 1 + U1;
         N := P4 - Pos;
         pragma Assert (Varint.Encodes (B, P1 + 1, T.Size));
         Lemma_Siz_Complete (B, P1 + 1, T.Size);
      end if;
   end Put_Obj;

   ----------------------------------------------------------------------------------------------------------------
   --  Lemmas

   procedure Lemma_Head_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      A2 : constant Offset := Ch_P2 (A, AP);
      A3 : constant Offset := Ch_P3 (A, AP);
      B2 : constant Offset := Ch_P2 (B, BP);
      B3 : constant Offset := Ch_P3 (B, BP);
   begin
      Lemma_Uv_Same (A, AP, B, BP);
      Lemma_Uv_Same (A, A2, B, B2);
      Lemma_Uv_Same (A, A3, B, B3);
      Lemma_Join (A, AP, B, BP, Uv_Len (A, AP), Uv_Len (A, A2));
      Lemma_Join (A, AP, B, BP, Uv_Len (A, AP) + Uv_Len (A, A2), Uv_Len (A, A3));
   end Lemma_Head_Unique;

   procedure Lemma_Th_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      A2 : constant Offset := Tbl_Next (A, AP);
      B2 : constant Offset := Tbl_Next (B, BP);
   begin
      Lemma_Uv_Same (A, AP, B, BP);
      Lemma_Uv_Same (A, A2, B, B2);
      Lemma_Join (A, AP, B, BP, Uv_Len (A, AP), Uv_Len (A, A2));
   end Lemma_Th_Unique;

   procedure Lemma_En_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
      KA    : constant Offset := Key_Off (A, AP);
      KB    : constant Offset := Key_Off (B, BP);
      KL    : constant Offset := Key_Len (A, AP);
      EA    : constant Offset := Key_Next (A, AP);
      EB    : constant Offset := Key_Next (B, BP);
      VL    : constant Offset := Val_Len (A, EA);
      L1    : constant Offset := Uv_Len (A, AP);
      L3    : constant Offset := Uv_Len (A, EA + 1);
   begin
      Lemma_Key_Val (A, AP);
      Lemma_Key_Val (B, BP);
      Lemma_Val_Val (A, EA);
      Lemma_Val_Val (B, EB);
      Lemma_Uv_Same (A, AP, B, BP);
      Lemma_Uv_Same (A, EA + 1, B, EB + 1);
      Lemma_One (A, EA, B, EB);
      pragma Assert (KA = AP + L1 and then KB = BP + L1);
      Lemma_Join (A, AP, B, BP, L1, KL);
      Lemma_Join (A, AP, B, BP, L1 + KL, 1);
      Lemma_Join (A, AP, B, BP, L1 + KL + 1, L3);
      Lemma_Join (A, AP, B, BP, L1 + KL + 1 + L3, VL);
   end Lemma_En_Unique;

   procedure Lemma_Ot_Unique (A : Bytes; AP : Offset; B : Bytes; BP : Offset) is
   begin
      Lemma_One (A, AP, B, BP);
      if A (AP) = Place_Inline then
         declare
            A2 : constant Offset := Uv_Next (A, AP + 1);
            B2 : constant Offset := Uv_Next (B, BP + 1);
            A3 : constant Offset := Uv_Next (A, A2);
            B3 : constant Offset := Uv_Next (B, B2);
         begin
            Lemma_Uv_Same (A, AP + 1, B, BP + 1);
            Lemma_Uv_Same (A, A2, B, B2);
            Lemma_Uv_Same (A, A3, B, B3);
            Lemma_Join (A, AP, B, BP, 1, Uv_Len (A, AP + 1));
            Lemma_Join (A, AP, B, BP, 1 + Uv_Len (A, AP + 1), Uv_Len (A, A2));
            Lemma_Join (A, AP, B, BP, 1 + Uv_Len (A, AP + 1) + Uv_Len (A, A2), Uv_Len (A, A3));
         end;
      else
         Lemma_Uv_Same (A, AP + 1, B, BP + 1);
         Lemma_Join (A, AP, B, BP, 1, Uv_Len (A, AP + 1));
      end if;
   end Lemma_Ot_Unique;

   procedure Lemma_Head_Reencode (B : Bytes; P : Offset) is
      H : constant Head := Ch_Of (B, P);
   begin
      Lemma_Uv_Sound (B, P);
      Lemma_Uv_Sound (B, Ch_P2 (B, P));
      Lemma_Uv_Sound (B, Ch_P3 (B, P));
      declare
         E : Bytes (0 .. Head_Size (H) - 1) := [others => 0];
         N : Offset;
      begin
         Put_Head (E, 0, H, N);
         Lemma_Head_Unique (E, 0, B, P);
         pragma Assert (E'Length = Ch_Next (B, P) - P and then Ranges.Same (E, 0, B, P, E'Length));
      end;
   end Lemma_Head_Reencode;

   procedure Lemma_Th_Reencode (B : Bytes; P : Offset) is
      T : constant Table_Head := Th_Of (B, P);
   begin
      Lemma_Uv_Sound (B, P);
      Lemma_Uv_Sound (B, Tbl_Next (B, P));
      declare
         E : Bytes (0 .. Th_Size (T) - 1) := [others => 0];
         N : Offset;
      begin
         Put_Th (E, 0, T, N);
         Lemma_Th_Unique (E, 0, B, P);
         pragma Assert (E'Length = Th_Next (B, P) - P and then Ranges.Same (E, 0, B, P, E'Length));
      end;
   end Lemma_Th_Reencode;

   procedure Lemma_En_Reencode (B : Bytes; P : Offset) is
      H  : constant Entry_Head := En_Of (B, P);
      KO : constant Offset := Key_Off (B, P);
      VO : constant Offset := En_Val_Off (B, P);
   begin
      Lemma_Uv_Sound (B, P);
      Lemma_Uv_Sound (B, Key_Next (B, P) + 1);
      Lemma_Key_Val (B, P);
      Lemma_Val_Val (B, Key_Next (B, P));
      declare
         E : Bytes (0 .. En_Size (H) - 1) := [others => 0];
         N : Offset;
      begin
         Put_En (E, 0, B, KO, H.Key_Len, B, VO, H.Val_Len, N);
         Lemma_Same_Rel (E, Key_Off (E, 0), B, KO, H.Key_Len);
         Lemma_Same_Rel (E, En_Val_Off (E, 0), B, VO, H.Val_Len);
         Lemma_En_Unique (E, 0, B, P);
         pragma Assert (E'Length = En_Next (B, P) - P and then Ranges.Same (E, 0, B, P, E'Length));
      end;
   end Lemma_En_Reencode;

   procedure Lemma_Obj_Reencode (B : Bytes; P : Offset) is
      T  : constant Tail := Ot_Of (B, P + Hash_Size);
      Q  : constant Offset := P + Hash_Size;
   begin
      if B (Q) = Place_Inline then
         Lemma_Uv_Sound (B, Q + 1);
         Lemma_Uv_Sound (B, Uv_Next (B, Q + 1));
         Lemma_Uv_Sound (B, Uv_Next (B, Uv_Next (B, Q + 1)));
      else
         Lemma_Uv_Sound (B, Q + 1);
      end if;
      declare
         E : Bytes (0 .. Hash_Size + Tail_Size (T) - 1) := [others => 0];
         N : Offset;
      begin
         Put_Obj (E, 0, B, P, T, N);
         Lemma_Same_Rel (E, 0, B, P, Hash_Size);
         Lemma_Ot_Unique (E, Hash_Size, B, Q);
         Lemma_Join (E, 0, B, P, Hash_Size, Ot_Next (B, Q) - Q);
         pragma Assert (E'Length = Ot_Next (B, Q) - P and then Ranges.Same (E, 0, B, P, E'Length));
      end;
   end Lemma_Obj_Reencode;

   ----------------------------------------------------------------------------------------------------------------
   --  The order of keys and hashes

   procedure Lemma_Lex_Skip (B : Bytes; AO, AL, BO, BL : Offset; K, N : Offset) is
   begin
      for J in reverse 0 .. N - 1 loop
         pragma Loop_Invariant (Lex_Le_From (B, AO, AL, BO, BL, K + J) = Lex_Le_From (B, AO, AL, BO, BL, K + N));
      end loop;
   end Lemma_Lex_Skip;

   function Lex_Le (B : Bytes; AO, AL, BO, BL : Offset) return Boolean is
      K : Offset := 0;
   begin
      --  Equal stretches of eight bytes first: the compiler compares each in one load.
      while AL >= 8 and then BL >= 8 and then K <= AL - 8 and then K <= BL - 8
        and then B (AO + K .. AO + K + 7) = B (BO + K .. BO + K + 7)
      loop
         pragma Loop_Invariant (K <= AL and then K <= BL);
         pragma Loop_Invariant (Lex_Le_From (B, AO, AL, BO, BL, 0) = Lex_Le_From (B, AO, AL, BO, BL, K));
         pragma Loop_Variant (Increases => K);
         pragma Assert (for all J in Offset range 0 .. 7 => B (AO + K + J) = B (BO + K + J));
         Lemma_Lex_Skip (B, AO, AL, BO, BL, K, 8);
         K := K + 8;
      end loop;
      while K < AL and then K < BL loop
         pragma Loop_Invariant (K <= AL and then K <= BL);
         pragma Loop_Invariant (Lex_Le_From (B, AO, AL, BO, BL, 0) = Lex_Le_From (B, AO, AL, BO, BL, K));
         pragma Loop_Variant (Increases => K);
         if B (AO + K) < B (BO + K) then
            return True;
         elsif B (AO + K) > B (BO + K) then
            return False;
         end if;
         K := K + 1;
      end loop;
      return AL <= BL;
   end Lex_Le;

   ----------------------------------------------------------------------------------------------------------------
   --  The cursor

   procedure Ck_Begin (B : Bytes; C : out Ck_Cursor; H : out Head; F : out Failures.Failure) is
      V1, V2, V3 : U64;
      P1, P2, P3 : Offset;
      Why        : Failures.Reason;
   begin
      C := Null_Cursor;
      H := (Next_Event => 0, Events => 0, Tables => 0);
      F := Failures.No_Failure;
      if B'Length = 0 then
         F := Failures.Corruption (Failures.Truncated_Body);
         return;
      end if;
      Read_Uv (B, 0, Failures.Truncated_Body, V1, P1, Why);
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
      H := (Next_Event => V1, Events => V2, Tables => V3);
      C := Null_Cursor;
      C.Pos := P3;
      C.Tables_Left := V3;
      C.Next_Event := V1;
      C.Events := V2;
      C.Len := B'Length;
      C.Check := Cursor_Check (B'Length);
   end Ck_Begin;

   --  The place of an object in a record, which decodeCheckpoint refuses: a segment that the checkpoint does not know,
   --  an offset before the first record or that does not fit an int64, a size over the bound of a body, or one that
   --  runs past the end of an int64 with the offset.
   function Bad_Location (Seg_Max, Seg, Off, Size : U64; Max_Body : U32) return Boolean;

   function Bad_Location (Seg_Max, Seg, Off, Size : U64; Max_Body : U32) return Boolean
   is (Seg = 0
       or else Seg > Seg_Max
       or else Off > Max_I64
       or else Off < First_Off
       or else Size > Max_I64
       or else Size > U64 (Max_Body)
       or else Size > Max_I64 - Off);

   --  The three parts of Ck_Next, each with the same postcondition.

   procedure Next_Tables
     (B    : Bytes;
      C    : in out Ck_Cursor;
      Item : out Ck_Item;
      Done : out Boolean;
      F    : out Failures.Failure)
   with
     Pre  => Cursor_Ok (B, C) and then C.Section = Section_Tables,
     Post => Ck_Post (B, C'Old, C, Item, Done, F);

   procedure Next_Tables
     (B    : Bytes;
      C    : in out Ck_Cursor;
      Item : out Ck_Item;
      Done : out Boolean;
      F    : out Failures.Failure)
   is
      T   : Piece;
      Cnt : U64;
      N1  : Offset;
      Why : Failures.Reason;
   begin
      Done := False;
      --  The keys of a table are checked when all of them have been read, as fromSorted does.
      if C.Viol /= 0 then
         Item := Null_Item;
         F := Failures.Corruption (Failures.Keys_Out_Of_Order);
         F.Span_Off := [C.Viol_Key_Off, C.Viol_Prev_Off];
         F.Span_Len := [C.Viol_Key_Len, C.Viol_Prev_Len];
         return;
      end if;
      if C.Tables_Left = 0 then
         Read_Uv (B, C.Pos, Failures.Truncated_Body, Cnt, N1, Why);
         if Why /= Failures.None then
            Item := Null_Item;
            F := Failures.Corruption (Why);
            return;
         end if;
         Item :=
           (Kind      => 4,
            Placement => 0,
            Id        => 0,
            Count     => Cnt,
            Key_Off   => 0,
            Key_Len   => 0,
            Val_Off   => 0,
            Val_Len   => 0,
            Hash_Off  => 0,
            Seg       => 0,
            Off       => 0,
            Size      => 0);
         F := Failures.No_Failure;
         C.Pos := N1;
         C.Objects_Left := Cnt;
         C.Section := Section_Objects;
         C.Has_Prev_Hash := 0;
      else
         Read_Tbl (B, C.Pos, Failures.Truncated_Body, T);
         if T.Why /= Failures.None then
            Item := Null_Item;
            F := Failures.Corruption (T.Why, T.A1);
            return;
         end if;
         if T.V <= C.Prev_Table then
            Item := Null_Item;
            F := Failures.Corruption (Failures.Tables_Out_Of_Order, T.V, C.Prev_Table);
            return;
         end if;
         Read_Uv (B, T.Next, Failures.Truncated_Body, Cnt, N1, Why);
         if Why /= Failures.None then
            Item := Null_Item;
            F := Failures.Corruption (Why);
            return;
         end if;
         if Cnt = 0 then
            Item := Null_Item;
            F := Failures.Corruption (Failures.Table_No_Keys, T.V);
            return;
         end if;
         Item :=
           (Kind      => 1,
            Placement => 0,
            Id        => T.V,
            Count     => Cnt,
            Key_Off   => 0,
            Key_Len   => 0,
            Val_Off   => 0,
            Val_Len   => 0,
            Hash_Off  => 0,
            Seg       => 0,
            Off       => 0,
            Size      => 0);
         F := Failures.No_Failure;
         C.Pos := N1;
         C.Tables_Left := C.Tables_Left - 1;
         C.Keys_Left := Cnt;
         C.Prev_Table := T.V;
         C.Has_Prev_Key := 0;
         C.Section := Section_Entries;
      end if;
   end Next_Tables;

   procedure Next_Entries
     (B    : Bytes;
      C    : in out Ck_Cursor;
      Item : out Ck_Item;
      Done : out Boolean;
      F    : out Failures.Failure)
   with
     Pre  => Cursor_Ok (B, C) and then C.Section = Section_Entries,
     Post => Ck_Post (B, C'Old, C, Item, Done, F);

   procedure Next_Entries
     (B    : Bytes;
      C    : in out Ck_Cursor;
      Item : out Ck_Item;
      Done : out Boolean;
      F    : out Failures.Failure)
   is
      K, V : Piece;
   begin
      Done := False;
      Read_Key (B, C.Pos, Failures.Truncated_Body, K);
      if K.Why /= Failures.None then
         Item := Null_Item;
         F := Failures.Corruption (K.Why, K.A1);
         return;
      end if;
      Read_Val (B, K.Next, Failures.Truncated_Body, V);
      if V.Why /= Failures.None then
         Item := Null_Item;
         F := Failures.Corruption (V.Why, V.A1);
         return;
      end if;
      Item :=
        (Kind      => 2,
         Placement => 0,
         Id        => 0,
         Count     => 0,
         Key_Off   => K.Next - K.Len,
         Key_Len   => K.Len,
         Val_Off   => V.Next - V.Len,
         Val_Len   => V.Len,
         Hash_Off  => 0,
         Seg       => 0,
         Off       => 0,
         Size      => 0);
      F := Failures.No_Failure;
      if C.Viol = 0
        and then C.Has_Prev_Key /= 0
        and then Lex_Le (B, K.Next - K.Len, K.Len, C.Prev_Key_Off, C.Prev_Key_Len)
      then
         C.Viol := 1;
         C.Viol_Key_Off := K.Next - K.Len;
         C.Viol_Key_Len := K.Len;
         C.Viol_Prev_Off := C.Prev_Key_Off;
         C.Viol_Prev_Len := C.Prev_Key_Len;
      end if;
      C.Prev_Key_Off := K.Next - K.Len;
      C.Prev_Key_Len := K.Len;
      C.Has_Prev_Key := 1;
      C.Pos := V.Next;
      C.Keys_Left := C.Keys_Left - 1;
      if C.Keys_Left = 0 then
         C.Section := Section_Tables;
      end if;
   end Next_Entries;

   procedure Next_Objects
     (B       : Bytes;
      Seg_Max : U64;
      P       : Params;
      C       : in out Ck_Cursor;
      Item    : out Ck_Item;
      Done    : out Boolean;
      F       : out Failures.Failure)
   with
     Pre  => Valid (P) and then Cursor_Ok (B, C) and then C.Section = Section_Objects,
     Post => Ck_Post (B, C'Old, C, Item, Done, F);

   procedure Next_Objects
     (B       : Bytes;
      Seg_Max : U64;
      P       : Params;
      C       : in out Ck_Cursor;
      Item    : out Ck_Item;
      Done    : out Boolean;
      F       : out Failures.Failure)
   is
      S               : Piece;
      V1, V2, V3      : U64;
      N1, N2, N3      : Offset;
      Why             : Failures.Reason;
   begin
      Done := False;
      if C.Objects_Left = 0 then
         if C.Pos /= B'Last + 1 then
            Item := Null_Item;
            F := Failures.Corruption (Failures.Trailing_Bytes);
            return;
         end if;
         if C.Next_Event = 0 or else C.Events >= C.Next_Event then
            Item := Null_Item;
            F := Failures.Corruption (Failures.Bad_Event_Counts, C.Events, C.Next_Event);
            return;
         end if;
         Item := Null_Item;
         F := Failures.No_Failure;
         Done := True;
         C.Section := Section_Done;
         return;
      end if;
      if B'Last + 1 - C.Pos < Hash_Size then
         Item := Null_Item;
         F := Failures.Corruption (Failures.Truncated_Body);
         return;
      end if;
      if C.Has_Prev_Hash /= 0 and then Lex_Le (B, C.Pos, Hash_Size, C.Prev_Hash_Off, Hash_Size) then
         Item := Null_Item;
         F := Failures.Corruption (Failures.Object_Out_Of_Order);
         F.Span_Off := [C.Pos, 0];
         F.Span_Len := [Hash_Size, 0];
         return;
      end if;
      N1 := C.Pos + Hash_Size;
      if N1 > B'Last then
         Item := Null_Item;
         F := Failures.Corruption (Failures.Truncated_Body);
         return;
      end if;
      case B (N1) is
         when Place_Inline =>
            Read_Uv (B, N1 + 1, Failures.Truncated_Body, V1, N2, Why);
            if Why /= Failures.None then
               Item := Null_Item;
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, N2, Failures.Truncated_Body, V2, N3, Why);
            if Why /= Failures.None then
               Item := Null_Item;
               F := Failures.Corruption (Why);
               return;
            end if;
            Read_Uv (B, N3, Failures.Truncated_Body, V3, N2, Why);
            if Why /= Failures.None then
               Item := Null_Item;
               F := Failures.Corruption (Why);
               return;
            end if;
            if Bad_Location (Seg_Max, V1, V2, V3, P.Max_Body) then
               Item := Null_Item;
               F := Failures.Corruption (Failures.Bad_Object_Location);
               F.Span_Off := [C.Pos, 0];
               F.Span_Len := [Hash_Size, 0];
               return;
            end if;
            Item :=
              (Kind      => 3,
               Placement => Place_Inline,
               Id        => 0,
               Count     => 0,
               Key_Off   => 0,
               Key_Len   => 0,
               Val_Off   => 0,
               Val_Len   => 0,
               Hash_Off  => C.Pos,
               Seg       => V1,
               Off       => V2,
               Size      => V3);
            F := Failures.No_Failure;
            C.Pos := N2;

         when Place_File =>
            Read_Siz (B, N1 + 1, Failures.Truncated_Body, S);
            if S.Why /= Failures.None then
               Item := Null_Item;
               F := Failures.Corruption (S.Why, S.A1);
               return;
            end if;
            Item :=
              (Kind      => 3,
               Placement => Place_File,
               Id        => 0,
               Count     => 0,
               Key_Off   => 0,
               Key_Len   => 0,
               Val_Off   => 0,
               Val_Len   => 0,
               Hash_Off  => C.Pos,
               Seg       => 0,
               Off       => 0,
               Size      => S.V);
            F := Failures.No_Failure;
            C.Pos := S.Next;

         when others =>
            Item := Null_Item;
            F := Failures.Corruption (Failures.Unknown_Placement, U64 (B (N1)));
            return;
      end case;
      C.Prev_Hash_Off := Item.Hash_Off;
      C.Has_Prev_Hash := 1;
      C.Objects_Left := C.Objects_Left - 1;
   end Next_Objects;

   procedure Ck_Next
     (B       : Bytes;
      Seg_Max : U64;
      P       : Params;
      C       : in out Ck_Cursor;
      Item    : out Ck_Item;
      Done    : out Boolean;
      F       : out Failures.Failure) is
   begin
      case C.Section is
         when Section_Tables  =>
            Next_Tables (B, C, Item, Done, F);

         when Section_Entries =>
            Next_Entries (B, C, Item, Done, F);

         when others          =>
            Next_Objects (B, Seg_Max, P, C, Item, Done, F);
      end case;
   end Ck_Next;
end Core.Checkpoints;
