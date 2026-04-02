.PHONY: build run test clean

build:
	go build -o bin/vista-mock .

run:
	VISTA_MOCK_CONFIG=config/rpcs.yaml go run .

test:
	go test ./...

docker-build:
	docker build -t vista-mock:latest .

docker-run:
	docker run --rm -p 9096:9096 -p 19205:19205 -p 8876:8876 \
		-v $(PWD)/config:/config \
		vista-mock:latest

clean:
	rm -f bin/vista-mock
