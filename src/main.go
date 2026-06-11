package main

import (
	"log"
	"os"
	"strings"

	tb "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/account"
	lbHttp "ledger-beetle/http"
	"ledger-beetle/transfer"
)

func main() {
	var tbAddresses []string
	if envVar := os.Getenv("TB_ADDRESSES"); envVar != "" {
		tbAddresses = strings.Split(envVar, ",")
	}
	if len(tbAddresses) == 0 {
		log.Fatalln("missing TigerBeetle addresses")
	}
	tbClient, err := tb.NewClient(tb.ToUint128(0), tbAddresses)
	if err != nil {
		log.Fatalf("failed to create TigerBeetle client: %v", err)
	}
	defer tbClient.Close()

	accRepo := account.NewRepository(tbClient)
	accService := account.NewService(accRepo)
	txRepo := transfer.NewRepository(tbClient)
	txService := transfer.NewService(txRepo)

	if err := lbHttp.NewServer(accService, txService).Run(); err != nil {
		log.Fatalf("failed to run the server: %v", err)
	}
}
