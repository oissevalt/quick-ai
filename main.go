package main

func main() {

}

type Secret string

func (Secret) String() string   { return "[REDACTED]" }
func (Secret) GoString() string { return `"[REDACTED]"` }
