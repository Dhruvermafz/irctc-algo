// Package seed fills the system with MOCK users and bookings on startup.
package seed

import (
	"fmt"
	"math/rand"

	"github.com/example/railsutra/internal/engine"
	"github.com/example/railsutra/internal/flood"
	"github.com/example/railsutra/internal/iam"
)

type Account struct{ Username, Password, Role string }

var Demo = []Account{
	{"superadmin", "super123", "SUPER_ADMIN"},
	{"admin", "admin123", "ADMIN"},
	{"staff", "staff123", "STAFF"},
	{"demo", "demo123", "CUSTOMER"},
}

// Users creates the demo accounts, ~40 mock customers and the flood bot.
func Users(s *iam.Store) (bot *iam.User, customers []*iam.User) {
	names := map[string]string{"superadmin": "Sushma Rao (Super Admin)", "admin": "Arvind Menon (Admin)", "staff": "Shabana Qureshi (Counter Staff)", "demo": "Dev Mehta"}
	for _, a := range Demo {
		u, _ := s.Create(iam.NewUser{Username: a.Username, Password: a.Password, Name: names[a.Username], Email: a.Username + "@railsutra.mock", Mobile: "9876500000", Roles: []string{a.Role}})
		if a.Role == "CUSTOMER" {
			customers = append(customers, u)
			s.SetMasterList(u.ID, []iam.SavedPax{
				{Name: "Dev Mehta", Age: 34, Gender: "M", Pref: "LB", Food: "VEG", IDType: "Aadhaar"},
				{Name: "Asha Mehta", Age: 63, Gender: "F", Pref: "LB", Food: "VEG", IDType: "Aadhaar", Senior: true},
				{Name: "Kabir Mehta", Age: 9, Gender: "M", Pref: "UB", Food: "NONVEG", IDType: "School ID"},
			})
		}
	}
	rng := rand.New(rand.NewSource(42))
	fn := []string{"Kiran", "Ravi", "Asha", "Imran", "Nisha", "Gopal", "Sunita", "Manoj", "Ritu", "Anil", "Leela", "Sameer", "Divya", "Prakash", "Fatima", "Joseph", "Bhavna", "Tarun", "Usha", "Wasim"}
	ln := []string{"Kumar", "Pillai", "Ghosh", "Shaikh", "Chauhan", "Rao", "Mishra", "Thomas", "Bhat", "Saxena"}
	for i := 1; i <= 40; i++ {
		u, err := s.Create(iam.NewUser{Username: fmt.Sprintf("cust%02d", i), Password: "pass123",
			Name: fn[rng.Intn(len(fn))] + " " + ln[rng.Intn(len(ln))], Email: fmt.Sprintf("cust%02d@example.mock", i), Mobile: fmt.Sprintf("98%08d", rng.Intn(1e8))})
		if err == nil {
			customers = append(customers, u)
		}
	}
	bot, _ = s.Create(iam.NewUser{Username: "loadbot", Password: fmt.Sprintf("%x", rng.Int63()), Name: "Flood Lab Bot", Roles: []string{"CUSTOMER"}, Bot: true})
	return bot, customers
}

// Bookings creates n random bookings spread over the next week or two.
func Bookings(e *engine.Engine, customers []*iam.User, n int) int {
	rng := rand.New(rand.NewSource(7))
	made := 0
	for i := 0; i < n; i++ {
		u := customers[rng.Intn(len(customers))]
		req := flood.RandomRequest(rng, e.Cat, 12)
		req.Passengers = flood.RandomPax(rng, 1+rng.Intn(4))
		a := engine.Actor{UserID: u.ID, Username: u.Username, Channel: "web", Exempt: true}
		v, _, err := e.Book(a, req, "")
		if err != nil {
			continue
		}
		made++
		roll := rng.Intn(100)
		switch {
		case roll < 85:
			e.Pay(u.Username, v.PNR, "success", "SIMULATED-UPI", false)
			if rng.Intn(100) < 6 {
				e.Cancel(u.Username, v.PNR, nil, "")
			}
		case roll < 90:
			e.Pay(u.Username, v.PNR, "fail", "SIMULATED-CARD", false)
		}
		// remaining ~10% stay HELD and expire naturally
	}
	return made
}
