package appwin

import (
	"fmt"

	"myos/plat1"
)

// Run is the crossos app entry. It declares a dependency on the host=windows
// platform module myos/plat1: on a Windows host the loader binds the import to
// the loaded platform module; on other hosts the dependency cannot be
// satisfied and loading fails with a host-mismatch error.
func Run() int {
	fmt.Println("appwin:", plat1.Who())
	return 0
}
