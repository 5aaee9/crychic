module crychic

go 1.27.4

require (
	github.com/AvrovaDonz2026/bergamot-go v0.0.1-DonzBuild
	github.com/abadojack/whatlanggo v1.0.1
	github.com/alecthomas/chroma/v2 v2.27.0
	github.com/ebitengine/purego v0.11.3
	github.com/klauspost/compress v1.20.2
	github.com/liustack/sqlite v0.9.0
	github.com/makiuchi-d/gozxing v0.1.1
	github.com/nsgo-dev/nsgo v0.6.0
	github.com/rs/zerolog v1.35.1
	github.com/thesyncim/gopus v0.2.11
	github.com/tidwall/gjson v1.21.3
	github.com/tidwall/sjson v1.2.12
	github.com/yuin/goldmark v1.8.7
	go.mau.fi/util v0.11.2-0.20261208185107-21e4fb43c84a
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/image v0.49.0
	golang.org/x/net v0.65.0
	golang.org/x/sync v0.25.0
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
	maunium.net/go/mautrix v0.33.1-0.20261213201413-cf6bee64bdf0
	mvdan.cc/xurls/v2 v2.7.0
)

require (
	cloud.google.com/go/compute/metadata v0.10.0 // indirect
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/dlclark/regexp2/v2 v2.14.0 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/gdamore/tcell/v3 v3.6.0 // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/google/licenseclassifier/v2 v2.0.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mattn/go-sqlite3 v1.14.55 // indirect
	github.com/modelcontextprotocol/go-sdk v1.9.1 // indirect
	github.com/petermattis/goid v0.0.0-20261202000921-637b57f4e54c // indirect
	github.com/rs/xid v1.6.0 // indirect
	github.com/segmentio/asm v1.2.1 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/sergi/go-diff v1.4.5 // indirect
	github.com/tidwall/match v1.2.0 // indirect
	github.com/tidwall/pretty v1.3.1 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	go.uber.org/nilaway v0.0.0-20261213234709-e1d86f105b6d // indirect
	golang.org/x/crypto v0.61.0 // indirect
	golang.org/x/exp v0.0.0-20261211212107-2c960c75c82f // indirect
	golang.org/x/exp/typeparams v0.0.0-20260908205506-85c1c2202aba // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/oauth2 v0.38.0 // indirect
	golang.org/x/term v0.49.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	golang.org/x/tools v0.54.0 // indirect
	golang.org/x/xerrors v0.0.0-20240903120638-7835f813f4da // indirect
	rsc.io/qr v0.2.0 // indirect
)

replace github.com/nsgo-dev/nsgo => github.com/crychic-dev/nsgo v0.0.0-20261215191146-7828efa178fa

replace maunium.net/go/mautrix => github.com/crychic-dev/mautrix-go v0.0.0-20261215193108-857044321fe4

tool (
	github.com/nsgo-dev/nsgo/cmd/nsgo
	go.uber.org/nilaway/cmd/nilaway
)
