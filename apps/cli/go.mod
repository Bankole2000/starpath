module github.com/Bankole2000/starpath/apps/cli

go 1.27.5

require (
	github.com/Bankole2000/starpath/packages/contracts v0.0.0
	github.com/Bankole2000/starpath/packages/core v0.0.0
	github.com/goccy/go-yaml v1.19.2
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.0.10
	github.com/zalando/go-keyring v0.2.9
	golang.org/x/sys v0.51.0
	golang.org/x/term v0.49.0
)

require (
	github.com/danieljoos/wincred v1.2.3 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace (
	github.com/Bankole2000/starpath/packages/contracts => ../../packages/contracts
	github.com/Bankole2000/starpath/packages/core => ../../packages/core
)
