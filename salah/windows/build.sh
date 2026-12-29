set -e
cd "$(dirname "$0")"
x86_64-w64-mingw32-windres --preprocessor=cat app.rc -O coff -o rsrc_windows_amd64.syso
gofmt -w *.go; go vet .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui" -o salah.exe .
go build -o salah-linux .
