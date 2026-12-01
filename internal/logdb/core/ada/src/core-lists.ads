--  The list of the segments in log/ (recover.go, listSegments, generations, upTo, beforeGap and consecutive): Go lists
--  them, the core decides on the list.
package Core.Lists with SPARK_Mode, Pure is
   --  The list is far shorter, and the bound keeps every sum of positions in it inside Offset.
   Max_List : constant := 2**40;

   --  Go's wr_seg_name: two 64-bit numbers. The list is overlaid on Go's memory, so the layout is fixed.
   type Seg_Name is record
      Gen   : U64;
      Index : U64;
   end record;

   for Seg_Name use
     record
       Gen   at 0 range 0 .. 63;
       Index at 8 range 0 .. 63;
     end record;

   type Seg_List is array (Offset range <>) of Seg_Name;

   function Less (A : Seg_Name; B : Seg_Name) return Boolean
   is (A.Gen < B.Gen or else (A.Gen = B.Gen and then A.Index < B.Index));

   --  The segments are in the order of generation and index, each name once, and the numbers start at 1.
   function Sorted (S : Seg_List) return Boolean
   is (S'First = 0
       and then S'Last < Max_List
       and then (for all I in S'Range => S (I).Gen >= 1 and then S (I).Index >= 1)
       and then (for all I in S'Range => (if I >= 1 then Less (S (I - 1), S (I)))));

   --  The generation of S (Hi - 1) has the segments S (Group_Start .. Hi - 1).
   function Group_Start (S : Seg_List; Hi : Offset) return Offset
   with
     Pre  => Sorted (S) and then Hi >= 1 and then Hi <= S'Length,
     Post =>
       Group_Start'Result < Hi
       and then (for all I in Group_Start'Result .. Hi - 1 => S (I).Gen = S (Hi - 1).Gen)
       and then (if Group_Start'Result > 0 then S (Group_Start'Result - 1).Gen /= S (Hi - 1).Gen);

   --  upTo: of the segments S (Lo .. Hi - 1), which are of one generation, those with an index up to Last. They are
   --  the first ones.
   function Up_To (S : Seg_List; Lo : Offset; Hi : Offset; Last : U64) return Offset
   with
     Pre  => Sorted (S) and then Lo <= Hi and then Hi <= S'Length,
     Post =>
       Up_To'Result <= Hi - Lo
       and then (for all K in 0 .. Up_To'Result - 1 => S (Lo + K).Index <= Last)
       and then (if Up_To'Result < Hi - Lo then S (Lo + Up_To'Result).Index > Last);

   --  beforeGap and consecutive: of the Count segments from S (Lo), the first ones have the indexes 1, 2, ...: Kept
   --  of them. If one has another index, Gap is the index that is missing; else it is 0.
   procedure Before_Gap (S : Seg_List; Lo : Offset; Count : Offset; Kept : out Offset; Gap : out U64)
   with
     Pre  => Sorted (S) and then Lo <= S'Length and then Count <= S'Length - Lo,
     Post =>
       Kept <= Count
       and then (for all K in 0 .. Kept - 1 => S (Lo + K).Index = U64 (K) + 1)
       and then (if Kept < Count
                 then Gap = U64 (Kept) + 1 and then S (Lo + Kept).Index /= U64 (Kept) + 1
                 else Gap = 0);
end Core.Lists;
