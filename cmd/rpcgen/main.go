// The application selects the external languages it supports.
package main

import (
	"github.com/seagull-rpc/seagull-rpc-ts/driver"
	"github.com/seagull-rpc/seagull-rpc/rpcgen"
)

func main() {
	rpcgen.Main(driver.TypeScript{}, driver.JavaScript{})
}
