module myos/wecron

go 1.26.0

require (
	github.com/google/uuid v1.6.0
	golang.org/x/image v0.45.0
	myos/wecronplat v0.0.0
)

replace myos/wecronplat => ./stub/wecronplat

require (
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)
