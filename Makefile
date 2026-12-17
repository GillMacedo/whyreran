.PHONY: test lint demo

RUN = go run ./plugin/scripts

test:
	test -z "$$(gofmt -l plugin tests examples)"
	go vet ./...
	cd examples/invoices && go vet ./...
	go test ./...

lint:
	claude plugin validate ./plugin --strict
	claude plugin validate . --strict

# The example runs re-ran on purpose, so -fail exits 1 there.
demo:
	$(RUN) diff examples/records/before.json examples/records/after.json
	$(RUN) explain examples/records/before.json
	$(RUN) diff examples/records/fixed-before.json examples/records/fixed-after.json
	$(RUN) diff -fail examples/records/before.json examples/records/after.json > /dev/null || test $$? -eq 1
