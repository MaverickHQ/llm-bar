package setup

// SetExecutable makes the page take path as this llm-bar's resolved path,
// the seam for Run at login's (phase 4's task 4.4, D74), and gives what
// puts the real one back. Only tests that don't run in parallel may set it.
func SetExecutable(path string) (restore func()) {
	old := executable
	executable = func() string { return path }
	return func() { executable = old }
}
