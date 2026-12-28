package contractspec

import "testing"

// Expected IDs were taken from the chain: CB23... is a Stellar Asset Contract
// according to getLedgerEntries (executable StellarAsset), and its emitted asset
// string is KALE:...; CD2QJ... emits transfer events with asset USDZ:....
func TestSACContractIDMatchesMainnetDeployments(t *testing.T) {
	cases := []struct {
		asset string
		want  string
	}{
		{"KALE:GBDVX4VELCDSQ54KQJYTNHXAHFLBCA77ZY2USQBM4CSHTTV7DME7KALE", "CB23WRDQWGSP6YPMY4UV5C4OW5CBTXKYN3XEATG7KJEZCXMJBYEHOUOV"},
		{"USDZ:GAKTLPC4ZV37SSCITQ5IS5AQ4WPF4CF4VZJQPPAROSGXMYOATF5U6XPR", "CD2QJMIYIUTFU45LOTPXBRQMPVKTW6NZ3GZEAAO3EHIDFKCMYVN7BZMW"},
	}
	for _, c := range cases {
		got, err := SACContractID(MainnetPassphrase, c.asset)
		if err != nil {
			t.Fatalf("%s: %v", c.asset, err)
		}
		if got != c.want {
			t.Fatalf("%s: got %s want %s", c.asset, got, c.want)
		}
	}
}

func TestSACContractIDRejectsBadAsset(t *testing.T) {
	for _, bad := range []string{"", "KALE", ":G", "TOOLONGASSETCODE1:GBDVX4VELCDSQ54KQJYTNHXAHFLBCA77ZY2USQBM4CSHTTV7DME7KALE"} {
		if _, err := SACContractID(MainnetPassphrase, bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
