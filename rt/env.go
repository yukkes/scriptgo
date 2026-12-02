package rt

import "os"

// LookupEnv reads an environment variable as the program sees it: through
// process.env (which node:process installs), so assignments to it count.
var LookupEnv = os.LookupEnv
