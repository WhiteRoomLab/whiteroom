with Interfaces.C;
with System;

--  The handlers of failed run-time checks, in place of the GNAT run time's (which the core does not link).
package Core.Checks with SPARK_Mode => Off is
   procedure Index_Check (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Index_Check";

   procedure Range_Check (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Range_Check";

   procedure Overflow_Check (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Overflow_Check";

   procedure Length_Check (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Length_Check";

   procedure Divide_By_Zero (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Divide_By_Zero";

   procedure Discriminant_Check (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Discriminant_Check";

   procedure Invalid_Data (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Invalid_Data";

   procedure Access_Check (File : System.Address; Line : Interfaces.C.int)
   with No_Return, Export, Convention => C, External_Name => "__gnat_rcheck_CE_Access_Check";
end Core.Checks;
