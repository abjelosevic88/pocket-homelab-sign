package server

import "testing"

func TestCheckPlacedKeepsOnlyBoxesNearTheirWords(t *testing.T) {
	runs := []textRun{
		{Page: 1, Text: "Potpis zakupca: ______", X: 0.1, Y: 0.8, W: 0.3, H: 0.02},
		{Page: 1, Text: "Datum:", X: 0.6, Y: 0.8, W: 0.08, H: 0.02},
		{Page: 1, Text: "Član 3. Zakupnina", X: 0.1, Y: 0.3, W: 0.3, H: 0.02},
	}
	in := []placedField{
		{Kind: "signature", Page: 1, X: 0.3, Y: 0.77, W: 0.25, H: 0.05, RecipientIndex: 1},
		{Kind: "date", Page: 1, X: 0.69, Y: 0.79, W: 0, H: 0, RecipientIndex: 9},
		{Kind: "signature", Page: 1, X: 0.3, Y: 0.3, W: 0.25, H: 0.05},   // next to "Zakupnina": not a signature line
		{Kind: "signature", Page: 2, X: 0.3, Y: 0.77, W: 0.25, H: 0.05},  // a page with no words
		{Kind: "stamp", Page: 1, X: 0.3, Y: 0.77, W: 0.25, H: 0.05},      // unknown kind
		{Kind: "signature", Page: 1, X: 0.95, Y: 0.79, W: 0.25, H: 0.05}, // pushed back inside the page
	}
	out := checkPlaced(in, runs, 2)
	if len(out) != 3 {
		t.Fatalf("kept %d: %+v", len(out), out)
	}
	if out[0].RecipientIndex != 1 || out[1].RecipientIndex != 0 || out[1].W <= 0 || out[1].H <= 0 {
		t.Fatalf("boxes %+v", out)
	}
	if out[2].X+out[2].W > 1.0001 {
		t.Fatalf("box outside the page: %+v", out[2])
	}
}
