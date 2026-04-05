package orxtr

import shimenv "github.com/mssoftjp/orxtr/internal/shimenv"

type tempFile = shimenv.TempFile

var defaultShimEnv = shimenv.Default()

var (
	execLookPath       = defaultShimEnv.Exec.LookPath
	execCommand        = defaultShimEnv.Exec.Command
	execCommandContext = defaultShimEnv.Exec.CommandContext
	execCmdWait        = defaultShimEnv.Exec.CmdWait

	osGetwd       = defaultShimEnv.OS.Getwd
	osCreateTemp  = defaultShimEnv.OS.CreateTemp
	osReadFile    = defaultShimEnv.OS.ReadFile
	osReadDir     = defaultShimEnv.OS.ReadDir
	osRename      = defaultShimEnv.OS.Rename
	osOpenFile    = defaultShimEnv.OS.OpenFile
	osExecutable  = defaultShimEnv.OS.Executable
	osUserHomeDir = defaultShimEnv.OS.UserHomeDir
	filepathAbs   = defaultShimEnv.OS.FilepathAbs
	filepathRel   = defaultShimEnv.OS.FilepathRel

	sqlOpenDB      = defaultShimEnv.DB.Open
	sqlRowsClose   = defaultShimEnv.DB.RowsClose
	sqlExecContext = defaultShimEnv.DB.ExecContext

	timeNow        = defaultShimEnv.Time.Now
	timeSleep      = defaultShimEnv.Time.Sleep
	validateResult = ValidateResult
)
