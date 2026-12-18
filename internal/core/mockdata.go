package core

import "fmt"

// All MOCK. Station names are real Indian cities so the demo feels
// familiar; train numbers, names, schedules and consists are invented.
var mockStations = []Station{
	{"NDLS", "New Delhi", "Delhi"},
	{"CNB", "Kanpur Central", "Uttar Pradesh"},
	{"PRYJ", "Prayagraj Jn", "Uttar Pradesh"},
	{"BSB", "Varanasi Jn", "Uttar Pradesh"},
	{"PNBE", "Patna Jn", "Bihar"},
	{"HWH", "Howrah Jn", "West Bengal"},
	{"AGC", "Agra Cantt", "Uttar Pradesh"},
	{"GWL", "Gwalior Jn", "Madhya Pradesh"},
	{"BPL", "Bhopal Jn", "Madhya Pradesh"},
	{"NGP", "Nagpur Jn", "Maharashtra"},
	{"BZA", "Vijayawada Jn", "Andhra Pradesh"},
	{"MAS", "Chennai Central", "Tamil Nadu"},
	{"KOTA", "Kota Jn", "Rajasthan"},
	{"JP", "Jaipur Jn", "Rajasthan"},
	{"ADI", "Ahmedabad Jn", "Gujarat"},
	{"BRC", "Vadodara Jn", "Gujarat"},
	{"ST", "Surat", "Gujarat"},
	{"MMCT", "Mumbai Central", "Maharashtra"},
	{"CSMT", "Mumbai CSMT", "Maharashtra"},
	{"PUNE", "Pune Jn", "Maharashtra"},
	{"SC", "Secunderabad Jn", "Telangana"},
	{"SBC", "KSR Bengaluru", "Karnataka"},
	{"MYS", "Mysuru Jn", "Karnataka"},
	{"ERS", "Ernakulam Jn", "Kerala"},
	{"TVC", "Thiruvananthapuram Central", "Kerala"},
	{"LKO", "Lucknow Charbagh", "Uttar Pradesh"},
	{"ASR", "Amritsar Jn", "Punjab"},
	{"UMB", "Ambala Cantt", "Haryana"},
	{"JAT", "Jammu Tawi", "Jammu & Kashmir"},
	{"GHY", "Guwahati", "Assam"},
	{"NJP", "New Jalpaiguri", "West Bengal"},
}

type leg struct {
	code string
	km   int
}

// route builds stops from a start time, average speed (km/h) and a
// default halt, so mock timetables stay self-consistent.
func route(startHHMM string, kmph float64, halt int, legs ...leg) []Stop {
	var h, m int
	fmt.Sscanf(startHHMM, "%d:%d", &h, &m)
	start := h*60 + m
	stops := make([]Stop, len(legs))
	for i, l := range legs {
		travel := int(float64(l.km) / kmph * 60)
		arr := start + travel
		dep := arr + halt
		s := Stop{Station: l.code, Km: l.km}
		if i == 0 {
			s.Arr = "--"
			s.Dep = hhmm(start)
			s.Day = 1
		} else if i == len(legs)-1 {
			s.Arr = hhmm(arr)
			s.Dep = "--"
			s.Day = arr/1440 + 1
		} else {
			s.Arr = hhmm(arr)
			s.Dep = hhmm(dep)
			s.Day = arr/1440 + 1
		}
		stops[i] = s
	}
	return stops
}

func hhmm(min int) string { min %= 1440; return fmt.Sprintf("%02d:%02d", min/60, min%60) }

var daily = [7]bool{true, true, true, true, true, true, true}

func days(s string) [7]bool { // "SMTWTFS" style mask with '-' for off days
	var d [7]bool
	for i := 0; i < 7 && i < len(s); i++ {
		d[i] = s[i] != '-'
	}
	return d
}

func mockTrains() []*Train {
	return []*Train{
		{Number: "22401", Name: "Ganga Meridian Express", Type: "Superfast", RunsOn: daily, Pantry: true,
			Stops:   route("16:55", 68, 5, leg{"NDLS", 0}, leg{"CNB", 440}, leg{"PRYJ", 634}, leg{"BSB", 764}, leg{"PNBE", 992}, leg{"HWH", 1450}),
			Coaches: []CoachSpec{{"1A", 1}, {"2A", 2}, {"3A", 4}, {"SL", 6}}},
		{Number: "22402", Name: "Ganga Meridian Express", Type: "Superfast", RunsOn: daily, Pantry: true,
			Stops:   route("15:40", 68, 5, leg{"HWH", 0}, leg{"PNBE", 458}, leg{"BSB", 686}, leg{"PRYJ", 816}, leg{"CNB", 1010}, leg{"NDLS", 1450}),
			Coaches: []CoachSpec{{"1A", 1}, {"2A", 2}, {"3A", 4}, {"SL", 6}}},
		{Number: "22611", Name: "Deccan Comet", Type: "Premium", RunsOn: days("-M-W-F-"), Pantry: true,
			Stops:   route("06:10", 82, 3, leg{"NDLS", 0}, leg{"AGC", 195}, leg{"GWL", 313}, leg{"BPL", 702}, leg{"NGP", 1092}, leg{"SC", 1667}, leg{"SBC", 2280}),
			Coaches: []CoachSpec{{"1A", 1}, {"2A", 3}, {"3A", 6}}},
		{Number: "22612", Name: "Deccan Comet", Type: "Premium", RunsOn: days("--T-T-S"), Pantry: true,
			Stops:   route("05:50", 82, 3, leg{"SBC", 0}, leg{"SC", 613}, leg{"NGP", 1188}, leg{"BPL", 1578}, leg{"GWL", 1967}, leg{"AGC", 2085}, leg{"NDLS", 2280}),
			Coaches: []CoachSpec{{"1A", 1}, {"2A", 3}, {"3A", 6}}},
		{Number: "20931", Name: "Arabian Coast Express", Type: "Superfast", RunsOn: daily, Pantry: true,
			Stops:   route("22:15", 64, 5, leg{"NDLS", 0}, leg{"JP", 308}, leg{"KOTA", 548}, leg{"ADI", 935}, leg{"BRC", 1035}, leg{"ST", 1164}, leg{"MMCT", 1427}),
			Coaches: []CoachSpec{{"2A", 2}, {"3A", 5}, {"SL", 8}}},
		{Number: "20932", Name: "Arabian Coast Express", Type: "Superfast", RunsOn: daily, Pantry: true,
			Stops:   route("21:30", 64, 5, leg{"MMCT", 0}, leg{"ST", 263}, leg{"BRC", 392}, leg{"ADI", 492}, leg{"KOTA", 879}, leg{"JP", 1119}, leg{"NDLS", 1427}),
			Coaches: []CoachSpec{{"2A", 2}, {"3A", 5}, {"SL", 8}}},
		{Number: "12077", Name: "Sahyadri Chair Link", Type: "Superfast", RunsOn: daily,
			Stops:   route("06:00", 75, 2, leg{"CSMT", 0}, leg{"PUNE", 192}),
			Coaches: []CoachSpec{{"CC", 6}, {"2S", 4}}},
		{Number: "12078", Name: "Sahyadri Chair Link", Type: "Superfast", RunsOn: daily,
			Stops:   route("17:45", 75, 2, leg{"PUNE", 0}, leg{"CSMT", 192}),
			Coaches: []CoachSpec{{"CC", 6}, {"2S", 4}}},
		{Number: "16341", Name: "Malabar Monsoon Mail", Type: "Mail/Express", RunsOn: daily,
			Stops:   route("19:20", 52, 5, leg{"MAS", 0}, leg{"SBC", 362}, leg{"MYS", 501}, leg{"ERS", 912}, leg{"TVC", 1133}),
			Coaches: []CoachSpec{{"2A", 1}, {"3A", 3}, {"SL", 9}}},
		{Number: "16342", Name: "Malabar Monsoon Mail", Type: "Mail/Express", RunsOn: daily,
			Stops:   route("17:05", 52, 5, leg{"TVC", 0}, leg{"ERS", 221}, leg{"MYS", 632}, leg{"SBC", 771}, leg{"MAS", 1133}),
			Coaches: []CoachSpec{{"2A", 1}, {"3A", 3}, {"SL", 9}}},
		{Number: "14615", Name: "Himgiri Frontier Express", Type: "Mail/Express", RunsOn: days("S--W--S"),
			Stops:   route("12:30", 55, 8, leg{"HWH", 0}, leg{"PNBE", 532}, leg{"LKO", 1003}, leg{"UMB", 1490}, leg{"ASR", 1690}, leg{"JAT", 1795}),
			Coaches: []CoachSpec{{"2A", 1}, {"3A", 3}, {"SL", 8}}},
		{Number: "22880", Name: "Coromandel Arrow", Type: "Superfast", RunsOn: daily, Pantry: true,
			Stops:   route("14:50", 70, 5, leg{"HWH", 0}, leg{"BZA", 1206}, leg{"MAS", 1661}),
			Coaches: []CoachSpec{{"1A", 1}, {"2A", 2}, {"3A", 5}, {"SL", 6}}},
		{Number: "15909", Name: "Brahmaputra Tea Valley Express", Type: "Mail/Express", RunsOn: days("-M--T--"),
			Stops:   route("08:40", 50, 10, leg{"NDLS", 0}, leg{"LKO", 512}, leg{"PNBE", 1000}, leg{"NJP", 1445}, leg{"GHY", 1880}),
			Coaches: []CoachSpec{{"2A", 1}, {"3A", 3}, {"SL", 7}}},
		{Number: "12955", Name: "Pink City Shatabdi Mock", Type: "Premium", RunsOn: days("SMTWTF-"),
			Stops:   route("06:05", 85, 2, leg{"NDLS", 0}, leg{"JP", 308}),
			Coaches: []CoachSpec{{"CC", 8}}},
	}
}
