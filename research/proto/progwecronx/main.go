// myos/wecronx is a normal Go program (entry main.main): the crossos launcher
// for the WeCronGo service. It depends on the OS-specific platform module
// myos/wecron (host=windows), which is loaded separately; its import of
// myos/wecron.Run binds to that module at load time.
package main

func main() { Run() }
