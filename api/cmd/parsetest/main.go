package main

import (
	"fmt"
	"os"

	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
)

func main() {
	data, err := os.ReadFile("/tmp/cmrevoke_payload.xml")
	if err != nil {
		panic(err)
	}
	result, err := edaxml.ParseCMRevoke(string(data))
	if err != nil {
		fmt.Println("PARSE ERROR:", err)
		return
	}
	fmt.Printf("MessageCode=%q\n", result.MessageCode)
	fmt.Printf("From=%q To=%q\n", result.From, result.To)
	fmt.Printf("ConversationID=%q\n", result.ConversationID)
	fmt.Printf("MeteringPoint=%q\n", result.MeteringPoint)
	fmt.Printf("ConsentID=%q\n", result.ConsentID)
	fmt.Printf("ConsentEnd=%q\n", result.ConsentEnd)
	fmt.Printf("ReasonKey=%d\n", result.ReasonKey)
	fmt.Printf("Reason=%q\n", result.Reason)
}
