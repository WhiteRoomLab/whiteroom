package body Core.Checks with SPARK_Mode => Off is
   use Interfaces.C;
   use type System.Address;

   procedure Write (Fd : int; Buf : System.Address; N : size_t)
   with Import, Convention => C, External_Name => "write";

   procedure C_Abort
   with Import, Convention => C, External_Name => "abort", No_Return;

   Max_File : constant := 4096;

   type Name_Chars is array (0 .. Max_File - 1) of Character;

   Prefix  : constant String := "whiteroom core: ";
   Joint   : constant String := " at ";
   Colon   : constant String := ":";
   Newline : constant String := [ASCII.LF];

   --  A failed check is a gap in the proof: stopping the process is safer than raising through the frames of Go.
   procedure Fail (Check : String; File : System.Address; Line : int)
   with No_Return;

   procedure Fail (Check : String; File : System.Address; Line : int) is
      Digits_Buf : String (1 .. 11);
      First      : Natural := Digits_Buf'Last + 1;
      Rest       : long := long (Line);
      Len        : Natural := 0;
   begin
      Write (2, Prefix'Address, Prefix'Length);
      Write (2, Check'Address, Check'Length);
      Write (2, Joint'Address, Joint'Length);
      if File /= System.Null_Address then
         declare
            Name : Name_Chars with Import, Address => File;
         begin
            while Len < Max_File and then Name (Len) /= Character'Val (0) loop
               Len := Len + 1;
            end loop;
         end;
         Write (2, File, size_t (Len));
      end if;
      Write (2, Colon'Address, Colon'Length);
      if Rest <= 0 then
         First := First - 1;
         Digits_Buf (First) := '0';
      end if;
      while Rest > 0 loop
         First := First - 1;
         Digits_Buf (First) := Character'Val (Character'Pos ('0') + Natural (Rest mod 10));
         Rest := Rest / 10;
      end loop;
      Write (2, Digits_Buf (First)'Address, size_t (Digits_Buf'Last - First + 1));
      Write (2, Newline'Address, Newline'Length);
      C_Abort;
   end Fail;

   procedure Index_Check (File : System.Address; Line : int) is
   begin
      Fail ("CE_Index_Check", File, Line);
   end Index_Check;

   procedure Range_Check (File : System.Address; Line : int) is
   begin
      Fail ("CE_Range_Check", File, Line);
   end Range_Check;

   procedure Overflow_Check (File : System.Address; Line : int) is
   begin
      Fail ("CE_Overflow_Check", File, Line);
   end Overflow_Check;

   procedure Length_Check (File : System.Address; Line : int) is
   begin
      Fail ("CE_Length_Check", File, Line);
   end Length_Check;

   procedure Divide_By_Zero (File : System.Address; Line : int) is
   begin
      Fail ("CE_Divide_By_Zero", File, Line);
   end Divide_By_Zero;

   procedure Discriminant_Check (File : System.Address; Line : int) is
   begin
      Fail ("CE_Discriminant_Check", File, Line);
   end Discriminant_Check;

   procedure Invalid_Data (File : System.Address; Line : int) is
   begin
      Fail ("CE_Invalid_Data", File, Line);
   end Invalid_Data;

   procedure Access_Check (File : System.Address; Line : int) is
   begin
      Fail ("CE_Access_Check", File, Line);
   end Access_Check;
end Core.Checks;
