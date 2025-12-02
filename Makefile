EXECUTABLE := kaudite
GITVERSION := $(shell git describe --dirty --always --tags --long)
PACKAGENAME := $(shell go list -m -f '{{.Path}}')

build: clean test
	go build -trimpath -ldflags "-X ${PACKAGENAME}/cmd.GitVersion=${GITVERSION}" -o ${EXECUTABLE} .

build-quick: clean
	go build -trimpath -ldflags "-X ${PACKAGENAME}/cmd.GitVersion=${GITVERSION}" -o ${EXECUTABLE} .

build-linux:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-X ${PACKAGENAME}/cmd.GitVersion=${GITVERSION}" -o ${EXECUTABLE}-linux .

clean:
	@rm -f ${EXECUTABLE}

test:
	go test -v ./...
