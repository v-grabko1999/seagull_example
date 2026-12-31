// The application selects the external languages it supports.
package main

import (
	"github.com/v-grabko1999/seagull-rpc-ts/driver"
	"github.com/v-grabko1999/seagull-rpc/rpcgen"
)

func main() {
	rpcgen.Main(driver.TypeScript{}, driver.JavaScript{})
}
