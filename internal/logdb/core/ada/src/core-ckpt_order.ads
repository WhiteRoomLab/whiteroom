with Core.Write_Model;

--  The write order of a checkpoint (checkpoint.go, writeCheckpointFile) as a step protocol, with a context of its own:
--  a checkpoint runs beside the commits, in the background, and the context of the writer (Core.Write_Order) is never
--  shared with it. Go decides what is written, and keeps the names, the bytes and the length and the CRC of the body,
--  which it streams in one instruction; the core orders the I/O of a checkpoint that Go has decided to write. Every
--  call says whether the writer has stopped, as Go's engine asks before each file operation of a checkpoint (docs 3.5,
--  3.6).
--
--  What the steps prove (each is a postcondition of every step, in Ckpt_Post; Begin_Ckpt carries its own):
--    Rule_K6:     Stopped (the writer has stopped, as some call said) never turns False; while it is set the
--                 instruction is a close of the temporary file, a hook point, the mark or an end, never a write or
--                 another file operation; while the file is open it is the close.
--    Rule_K6_Sync: a failed sync of the temporary file does not stop the writer: it ends in Fail, after the close and,
--                 unless the writer has stopped, the remove of the temporary file, and never in a rename.
--    Rule_K5a:    the rename to the checkpoint comes only when the temporary file was closed after an OK sync with
--                 nothing written since (Tmp_Synced: set by the OK sync, and no write comes after it); the sync of
--                 the engine's directory comes only after the rename; the mark, and Done, only after its OK outcome.
--    Rule_K_Flags: the file is made, and open, only by the OK create and closed only by a close; what was done (made,
--                 renamed, directory synced) is never undone; the removal is chosen by a failed outcome; the end is
--                 Fail only after a failed outcome or in the cleanup that removes, Stop only when nothing has failed,
--                 and Done only after the sync of the directory.
--  That Go does what the instructions say, and what the outcomes mean (a sync that returned OK makes the file durable;
--  a failed sync makes nothing durable), is not proved: it is the model of the file system (docs 3.5, 3.6). So is the
--  stop between the writes that make up the body, which Go's writer of the body asks for before each of them.
package Core.Ckpt_Order with SPARK_Mode, Pure is
   use Core.Write_Model;

   Ckp_Header_Len : constant := 64;   --  the header of a checkpoint, written at 0 after the body

   --  Each phase is the instruction that is waiting for its outcome (Ph_K_Idle: none).
   type Ckpt_Phase is
     (Ph_K_Idle,
      Ph_K_Create,
      Ph_K_Body,
      Ph_K_Header,
      Ph_K_Sync,
      Ph_K_Close,
      Ph_K_Point_Synced,
      Ph_K_Rename,
      Ph_K_Point_Renamed,
      Ph_K_Sync_Dir,
      Ph_K_Mark,
      Ph_K_Point_Done,
      --  the cleanup of a file that failed (the close that Go does not look at, the remove)
      Ph_K_Cl_Close,
      Ph_K_Cl_Remove);

   --  What the context keeps: scalars only.
   type Ckpt_Context is record
      Phase        : Ckpt_Phase := Ph_K_Idle;
      Stopped      : Boolean := False;   --  the writer has stopped
      Created      : Boolean := False;   --  the temporary file was made
      Open         : Boolean := False;   --  it was made, and not closed
      Tmp_Synced   : Boolean := False;   --  it was synced with OK, after its last write
      Renamed      : Boolean := False;   --  it was renamed to the checkpoint, with OK
      Dir_Synced   : Boolean := False;   --  the engine's directory was synced with OK, after the rename
      Sync_Failed  : Boolean := False;   --  the sync of the temporary file failed
      Clean_Remove : Boolean := False;   --  the cleanup removes the file, unless the writer has stopped, and fails
      Clean_Stop   : Boolean := False;   --  the cleanup ends the checkpoint with the stop of the writer
   end record;

   Null_Ckpt : constant Ckpt_Context :=
     (Phase        => Ph_K_Idle,
      Stopped      => False,
      Created      => False,
      Open         => False,
      Tmp_Synced   => False,
      Renamed      => False,
      Dir_Synced   => False,
      Sync_Failed  => False,
      Clean_Remove => False,
      Clean_Stop   => False);

   --  Nothing has happened to the file but its making and its writes.
   function Writing (C : Ckpt_Context) return Boolean
   is (C.Created
       and then C.Open
       and then not C.Tmp_Synced
       and then not C.Renamed
       and then not C.Dir_Synced
       and then not C.Sync_Failed
       and then not C.Clean_Remove
       and then not C.Clean_Stop);

   --  The file is synced and closed, and not yet renamed.
   function Closed_Synced (C : Ckpt_Context) return Boolean
   is (C.Created
       and then not C.Open
       and then C.Tmp_Synced
       and then not C.Renamed
       and then not C.Dir_Synced
       and then not C.Sync_Failed
       and then not C.Clean_Remove
       and then not C.Clean_Stop);

   --  The file is renamed; whether the directory is synced is for the caller.
   function Placed (C : Ckpt_Context) return Boolean
   is (C.Created
       and then not C.Open
       and then C.Tmp_Synced
       and then C.Renamed
       and then not C.Sync_Failed
       and then not C.Clean_Remove
       and then not C.Clean_Stop);

   function Phase_Ok (C : Ckpt_Context) return Boolean
   is (case C.Phase is
         when Ph_K_Idle                           => not C.Open,
         when Ph_K_Create                         =>
           not C.Stopped
           and then not C.Created
           and then not C.Open
           and then not C.Tmp_Synced
           and then not C.Renamed
           and then not C.Dir_Synced
           and then not C.Sync_Failed
           and then not C.Clean_Remove
           and then not C.Clean_Stop,
         when Ph_K_Body | Ph_K_Header | Ph_K_Sync => not C.Stopped and then Writing (C),
         when Ph_K_Close                          => C.Open and then C.Created and then C.Tmp_Synced
                                                     and then not C.Renamed
                                                     and then not C.Dir_Synced
                                                     and then not C.Sync_Failed
                                                     and then not C.Clean_Remove
                                                     and then not C.Clean_Stop,
         when Ph_K_Point_Synced                   => Closed_Synced (C) and then not C.Dir_Synced,
         when Ph_K_Rename                         => not C.Stopped and then Closed_Synced (C) and then not C.Dir_Synced,
         when Ph_K_Point_Renamed                  => Placed (C) and then not C.Dir_Synced,
         when Ph_K_Sync_Dir                       => not C.Stopped and then Placed (C) and then not C.Dir_Synced,
         when Ph_K_Mark | Ph_K_Point_Done         => Placed (C) and then C.Dir_Synced,
         when Ph_K_Cl_Close                       =>
           C.Created
           and then C.Open
           and then not C.Renamed
           and then not C.Dir_Synced
           and then C.Clean_Remove /= C.Clean_Stop
           and then (if C.Clean_Stop then C.Stopped)
           and then (if C.Sync_Failed then C.Clean_Remove),
         when Ph_K_Cl_Remove                      =>
           C.Created
           and then not C.Open
           and then not C.Renamed
           and then not C.Dir_Synced
           and then not C.Stopped
           and then C.Clean_Remove
           and then not C.Clean_Stop);

   function Valid_Ckpt (C : Ckpt_Context) return Boolean
   is (Phase_Ok (C));

   --  What the outcome of the instruction that is waiting can be: a point is Ok or Aborted, the mark Ok, the rest Ok
   --  or Failed.
   function Outcome_Ok (Ph : Ckpt_Phase; O : Outcome_Kind) return Boolean
   is (case Ph is
         when Ph_K_Idle                                                  => False,
         when Ph_K_Point_Synced | Ph_K_Point_Renamed | Ph_K_Point_Done    => O /= O_Failed,
         when Ph_K_Mark                                                  => O = O_Ok,
         when others                                                     => O /= O_Aborted);

   --  Rule 6 for the checkpoint: the writer's stop is kept, and after it only the close of the file is done to it.
   function Rule_K6 (Old : Ckpt_Context; Nw : Ckpt_Context; S : Boolean; Ins : Instr) return Boolean
   is (Nw.Stopped = (Old.Stopped or else S)
       and then (if Nw.Stopped then Ins.Kind in K_Close | K_Point | K_Mark | K_Done | K_Fail | K_Stop)
       and then (if Nw.Stopped and then Nw.Open then Ins.Kind = K_Close)
       and then not (Nw.Stopped and then Is_Write (Ins.Kind)));

   --  Rule 6 for a failed sync of the file: it does not stop the writer, and it is not renamed: the file is closed and
   --  removed (unless the writer has stopped), and the checkpoint fails.
   function Rule_K6_Sync (Old : Ckpt_Context; Nw : Ckpt_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Nw.Sync_Failed and then not Old.Sync_Failed then Old.Phase = Ph_K_Sync and then O = O_Failed)
       and then (if Old.Phase = Ph_K_Sync and then O = O_Failed
                 then Nw.Sync_Failed and then Ins.Kind = K_Close and then Ins.Ignore)
       and then (if Old.Sync_Failed then Nw.Sync_Failed)
       and then (if Nw.Sync_Failed then Ins.Kind in K_Close | K_Remove | K_Fail)
       and then (if Old.Sync_Failed and then Old.Phase = Ph_K_Cl_Close and then not Nw.Stopped
                 then Ins.Kind = K_Remove and then Ins.Ignore));

   --  Rule 5 (a) for the checkpoint: the rename comes only after the OK sync of the file, with no write since; the mark
   --  only after the OK sync of the engine's directory after the rename.
   function Rule_K5a (Old : Ckpt_Context; Nw : Ckpt_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Rename then Nw.Tmp_Synced and then not Nw.Open and then Ins.Role = R_Ckp_Temp)
       and then (if Ins.Kind in K_Create | K_Write then not Nw.Tmp_Synced)
       and then (if Nw.Tmp_Synced and then not Old.Tmp_Synced then O = O_Ok and then Old.Phase = Ph_K_Sync)
       and then (if Old.Tmp_Synced then Nw.Tmp_Synced)
       and then (if Ins.Kind = K_Sync_Dir then Nw.Renamed and then Ins.Role = R_Root)
       and then (if Nw.Renamed and then not Old.Renamed then O = O_Ok and then Old.Phase = Ph_K_Rename)
       and then (if Nw.Dir_Synced and then not Old.Dir_Synced
                 then O = O_Ok and then Old.Phase = Ph_K_Sync_Dir and then Nw.Renamed)
       and then (if Ins.Kind = K_Mark then Nw.Dir_Synced and then Nw.Renamed)
       and then (if Ins.Kind = K_Done then Nw.Dir_Synced));

   --  What the instructions on the temporary file are, and what ends the checkpoint.
   function Rule_K_Ends (Nw : Ckpt_Context; Ins : Instr) return Boolean
   is ((if Ins.Kind = K_Remove
        then
          Ins.Role = R_Ckp_Temp
          and then Ins.Ignore
          and then Nw.Created
          and then not Nw.Open
          and then not Nw.Renamed
          and then not Nw.Stopped)
       and then (if Ins.Kind = K_Close
                 then Ins.Role = R_Ckp_Temp and then Nw.Open and then Ins.Ignore = (Nw.Phase = Ph_K_Cl_Close))
       and then (if Ins.Kind in K_Done | K_Fail | K_Stop then Nw.Phase = Ph_K_Idle else Nw.Phase /= Ph_K_Idle)
       and then (if Ins.Kind = K_Stop then Nw.Stopped and then not Nw.Sync_Failed));

   --  What the flags of the file and the kind of an end follow: the file is made, and open, only by the OK create, and
   --  closed only by a close; what was done is not undone; the removal is chosen by a failed outcome; the end is Fail
   --  only after a failed outcome or in the cleanup that removes, Stop only when nothing has failed (after an OK
   --  outcome, the hook that is ignored, or the cleanup that stops), and Done only after the sync of the directory.
   function Rule_K_Flags (Old : Ckpt_Context; Nw : Ckpt_Context; O : Outcome_Kind; Ins : Instr) return Boolean
   is ((if Old.Open and then not Nw.Open then Old.Phase in Ph_K_Close | Ph_K_Cl_Close)
       and then (if Nw.Open and then not Old.Open then Old.Phase = Ph_K_Create and then O = O_Ok)
       and then (if Nw.Created and then not Old.Created then Old.Phase = Ph_K_Create and then O = O_Ok)
       and then (if Old.Created then Nw.Created)
       and then (if Old.Renamed then Nw.Renamed)
       and then (if Old.Dir_Synced then Nw.Dir_Synced)
       and then (if Nw.Clean_Remove and then not Old.Clean_Remove then O /= O_Ok)
       and then (if Ins.Kind = K_Fail then O /= O_Ok or else Old.Clean_Remove)
       and then (if Ins.Kind = K_Stop
                 then
                   not Old.Clean_Remove
                   and then (O = O_Ok or else Old.Phase in Ph_K_Point_Renamed | Ph_K_Cl_Close))
       and then (if Nw.Dir_Synced and then Nw.Phase = Ph_K_Idle then Ins.Kind = K_Done));

   function Ckpt_Post
     (Old : Ckpt_Context; Nw : Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : Instr) return Boolean
   is (Valid_Ckpt (Nw)
       and then Ins.Kind /= K_None
       and then Rule_K6 (Old, Nw, S, Ins)
       and then Rule_K6_Sync (Old, Nw, O, Ins)
       and then Rule_K5a (Old, Nw, O, Ins)
       and then Rule_K_Flags (Old, Nw, O, Ins)
       and then Rule_K_Ends (Nw, Ins));

   --  A checkpoint begins; S says whether the writer has stopped, which ends it without I/O.
   procedure Begin_Ckpt (C : out Ckpt_Context; S : Boolean; Ins : out Instr)
   with
     Post =>
       Valid_Ckpt (C)
       and then Rule_K6 (Null_Ckpt, C, S, Ins)
       and then Rule_K5a (Null_Ckpt, C, O_Ok, Ins)
       and then Rule_K_Flags (Null_Ckpt, C, O_Ok, Ins)
       and then Rule_K_Ends (C, Ins)
       and then C.Stopped = S
       and then (if S
                 then Ins.Kind = K_Stop
                 else Ins.Kind = K_Create and then Ins.Role = R_Ckp_Temp and then C.Phase = Ph_K_Create);

   --  The outcome of the instruction that is waiting, and whether the writer has stopped: the next instruction.
   procedure Next_Ckpt (C : in out Ckpt_Context; O : Outcome_Kind; S : Boolean; Ins : out Instr)
   with
     Pre  => C.Phase /= Ph_K_Idle and then Valid_Ckpt (C) and then Outcome_Ok (C.Phase, O),
     Post => Ckpt_Post (C'Old, C, O, S, Ins);
end Core.Ckpt_Order;
