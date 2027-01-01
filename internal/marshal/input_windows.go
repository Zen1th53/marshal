package marshal

import "os"

const stopOnEOF = true

func watchInput(*os.File) bool { return true }
