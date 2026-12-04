package etnet

import "testing"

const searchPage = `<table>
<tr class="ETFfoList evenRow" style="height:35px"><td><a href="etf_detail.php?etfcode=02800" target="_blank">02800</a></td><td class="LipName"><a href="etf_detail.php?etfcode=02800" target="_blank">TRACKER FUND<br></a></td><td >Hang Seng Index</td><td align="right"></td><td align="right"><span class="down"><span style="color:#000000; font-weight:normal;">HKD</span><br>23.000</span></td><td align="right">0.701%</td><td align="right">11.893B</td><td align="right">130.893B</td><td align="right">+0.75%</td><td align="right"></td></tr>
<tr class="ETFfoList oddRow" style="height:35px"><td><a href="etf_detail.php?etfcode=82800" target="_blank">82800</a></td><td class="LipName"><a href="etf_detail.php?etfcode=82800" target="_blank">TRACKER FUND-R<br><a href="../stocks/breakrecord.php"><span class="Alert down">Break 52W Lo</span></a></a></td><td >Hang Seng Index</td><td align="right"></td><td align="right"><span class="down"><span style="color:#000000; font-weight:normal;">RMB</span><br>19.530</span></td><td align="right">0.774%</td><td align="right">1.297M</td><td align="right">111.145B</td><td align="right">+0.65%</td><td align="right"></td></tr>
<tr class="ETFfoList evenRow" style="height:35px"><td><a href="etf_detail.php?etfcode=03033" target="_blank">03033</a></td><td class="LipName"><a href="etf_detail.php?etfcode=03033" target="_blank">CSOP HS TECH<br></a></td><td >Hang Seng TECH Index</td><td align="right"></td><td align="right"><span class="down"><span style="color:#000000; font-weight:normal;">HKD</span><br>3.378</span></td><td align="right">-1.973%</td><td align="right">9.268B</td><td align="right">50.080B</td><td align="right">-2.03%</td><td align="right"></td></tr>
<tr class="ETFfoList oddRow" style="height:35px"><td><a href="etf_detail.php?etfcode=09067" target="_blank">09067</a></td><td class="LipName"><a href="etf_detail.php?etfcode=09067" target="_blank">ISHARESHSTECH-U<br></a></td><td >Hang Seng TECH Index</td><td align="right"></td><td align="right"><span class="down"><span style="color:#000000; font-weight:normal;">USD</span><br>0.929</span></td><td align="right">-2.004%</td><td align="right">302,408</td><td align="right">1.370B</td><td align="right">-2.11%</td><td align="right"></td></tr>
<tr class="ETFfoList evenRow" style="height:35px"><td><a href="etf_detail.php?etfcode=09067" target="_blank">09067</a></td><td class="LipName"><a href="etf_detail.php?etfcode=09067" target="_blank">ISHARESHSTECH-U<br></a></td><td align="right" >0.824<br>Semi-Year</td><td align="right">-6.287%</td><td align="right">-23.435%</td><td align="right">-27.618%</td><td align="right">-37.319%</td><td align="right">-10.085%</td><td align="right"></td></tr>
</table>`

func TestParseFiltersUnderlying(t *testing.T) {
	products := parse([]byte(searchPage), "Hang Seng Index")
	if len(products) != 2 {
		t.Fatalf("want 2 products, got %d: %+v", len(products), products)
	}
	if products[0].Code != "02800" || products[0].Name != "TRACKER FUND" || products[0].Currency != "HKD" {
		t.Errorf("unexpected first product: %+v", products[0])
	}
	if products[1].Code != "82800" || products[1].Name != "TRACKER FUND-R" || products[1].Currency != "RMB" {
		t.Errorf("unexpected second product: %+v", products[1])
	}
}

func TestParseDedupesAndSkipsOtherTables(t *testing.T) {
	products := parse([]byte(searchPage), "Hang Seng TECH Index")
	if len(products) != 2 {
		t.Fatalf("want 2 products, got %d: %+v", len(products), products)
	}
	for _, p := range products {
		if p.Code == "09067" && p.Name != "ISHARESHSTECH-U" {
			t.Errorf("name with alert tag not cleaned: %q", p.Name)
		}
	}
}
