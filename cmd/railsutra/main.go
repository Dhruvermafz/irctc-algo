// Command railsutra runs the whole mock railway system in one binary:
// booking engine + REST API + passenger site (/) + admin console (/admin/).
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	_ "time/tzdata"

	"github.com/example/railsutra/internal/api"
	"github.com/example/railsutra/internal/core"
	"github.com/example/railsutra/internal/engine"
	"github.com/example/railsutra/internal/flood"
	"github.com/example/railsutra/internal/iam"
	"github.com/example/railsutra/internal/ledger"
	"github.com/example/railsutra/internal/seed"
	"github.com/example/railsutra/web"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	seedN := flag.Int("seed", 1500, "number of mock bookings to create at startup")
	flag.Parse()

	l := ledger.New(100000)
	cat := core.NewCatalog()
	e := engine.New(cat, l)
	store := iam.NewStore()
	bot, customers := seed.Users(store)

	t0 := time.Now()
	n := seed.Bookings(e, customers, *seedN)
	log.Printf("seeded %d mock bookings across %d train runs in %v", n, len(e.Runs()), time.Since(t0).Round(time.Millisecond))

	port := *addr
	if port[0] == ':' {
		port = "127.0.0.1" + port
	}
	var botTok string
	lab := &flood.Lab{E: e, L: l, BaseURL: "http://" + port, Bot: engine.Actor{UserID: bot.ID, Username: bot.Username, Channel: "flood", Exempt: true},
		Token: func() string {
			if _, err := store.Authenticate(botTok); err != nil {
				botTok = store.IssueToken(bot.ID, 24*time.Hour)
			}
			return botTok
		}}

	srv := &api.Server{E: e, IAM: store, L: l, Lab: lab, Web: web.FS}
	l.Append("system.started", "system", "railsutra", map[string]any{"seededBookings": n})

	fmt.Printf(`
  RailSutra MOCK railway system
  ------------------------------------------------------------
  Passenger site : http://localhost%[1]s/
  Admin console  : http://localhost%[1]s/admin/
  Demo logins    : superadmin/super123  admin/admin123
                   staff/staff123       demo/demo123   (cust01..cust40 / pass123)
  All trains, fares, users and payments are simulated.
`, *addr)
	hs := &http.Server{Addr: *addr, Handler: srv.Routes(), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(hs.ListenAndServe())
}
