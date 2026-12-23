package chattransport

// DriverOptions is what every session driver is built from.
type DriverOptions struct {
	// Runner starts provider processes; nil uses ExecRunner.
	Runner Runner
	// Generation is the number of the first process. A host that continues a
	// recorded session passes the number after the last one it recorded. Zero
	// means one.
	Generation uint64
}

// DriverFactory builds an unstarted driver. Which provider gets one, and with
// which rights, is decided in one table of the host, not here.
type DriverFactory func(DriverOptions) (SessionDriver, error)
