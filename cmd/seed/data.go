package main

// Demo catalogue. Everything created by the seed command is DEMO DATA:
// accounts use the @demo.servicesphere.local domain and are listed in the README.

type categorySeed struct {
	Slug, Name, NameBN, Icon, Description string
	Keywords                              []string
}

var categories = []categorySeed{
	{"ac-repair", "AC Repair & Servicing", "এসি সার্ভিসিং", "snowflake", "Installation, servicing, gas refill and repair of air conditioners.",
		[]string{"ac", "air conditioner", "aircon", "cooling", "not cooling", "compressor", "gas refill", "noise", "split ac", "এসি", "ঠান্ডা"}},
	{"electrical", "Electrical", "ইলেকট্রিক্যাল", "zap", "Wiring, fittings, fans, lights, breakers and safety checks.",
		[]string{"electrician", "wiring", "switch", "socket", "fan", "light", "short circuit", "power", "breaker", "ইলেকট্রিশিয়ান", "বিদ্যুৎ"}},
	{"plumbing", "Plumbing", "প্লাম্বিং", "droplets", "Leaks, pipes, taps, drains, toilets and water pumps.",
		[]string{"plumber", "leak", "pipe", "tap", "drain", "toilet", "water", "pump", "clog", "প্লাম্বার", "পানি"}},
	{"cleaning", "Home Cleaning", "ঘর পরিষ্কার", "sparkles", "Deep cleaning for homes, kitchens, bathrooms, sofas and carpets.",
		[]string{"cleaning", "deep clean", "sofa", "carpet", "kitchen", "bathroom", "dust", "পরিষ্কার"}},
	{"laptop-repair", "Laptop & Computer Repair", "ল্যাপটপ মেরামত", "laptop", "Diagnostics, overheating, screen, battery, upgrades and data recovery.",
		[]string{"laptop", "computer", "pc", "overheating", "hot", "shuts down", "fan", "battery", "screen", "slow", "virus", "ল্যাপটপ", "কম্পিউটার"}},
	{"phone-repair", "Mobile Repair", "মোবাইল মেরামত", "smartphone", "Screen, battery, charging port and software repair for phones.",
		[]string{"phone", "mobile", "screen broken", "battery", "charging", "iphone", "android", "ফোন", "মোবাইল"}},
	{"appliance-repair", "Appliance Repair", "যন্ত্রপাতি মেরামত", "refrigerator", "Refrigerators, washing machines, microwaves and ovens.",
		[]string{"fridge", "refrigerator", "washing machine", "microwave", "oven", "appliance", "ফ্রিজ"}},
	{"painting", "Painting & Waterproofing", "রং ও ওয়াটারপ্রুফিং", "paintbrush", "Interior and exterior painting, damp treatment and waterproofing.",
		[]string{"paint", "painting", "wall", "colour", "color", "damp", "waterproofing", "রং"}},
	{"pest-control", "Pest Control", "পোকামাকড় নিয়ন্ত্রণ", "bug", "Cockroach, termite, mosquito, rodent and bed-bug treatment.",
		[]string{"pest", "cockroach", "termite", "mosquito", "rats", "bed bugs", "পোকা", "তেলাপোকা"}},
	{"tutoring", "Tutoring", "টিউশন", "graduation-cap", "Home and online tutors for school, college and admission tests.",
		[]string{"tutor", "math", "physics", "english", "exam", "ssc", "hsc", "admission", "শিক্ষক", "টিউটর"}},
	{"beauty", "Beauty & Grooming at Home", "বিউটি সার্ভিস", "scissors", "Haircuts, facials, make-up and grooming at your home.",
		[]string{"haircut", "salon", "facial", "makeup", "bridal", "grooming", "পার্লার"}},
	{"moving", "Moving & Shifting", "বাসা বদল", "truck", "Packing, moving and house shifting within the city.",
		[]string{"moving", "shifting", "packers", "movers", "house shift", "truck", "বাসা বদল"}},
}

type serviceSeed struct {
	Category, Title, Description string
	PriceTaka                    int64
	Minutes                      int
	Tags                         []string
	Location                     string
}

type providerSeed struct {
	Email, Owner, Business, City, Bio string
	Areas                             []string
	Years                             int
	Services                          []serviceSeed
	// Review bias used to generate realistic historical feedback.
	Strengths, Weaknesses []string
	Quality               float64 // average rating tendency 1..5
}

var providers = []providerSeed{
	{"coolbreeze@demo.servicesphere.local", "Rahim Uddin", "CoolBreeze AC Care", "Dhaka",
		"Honest AC technicians with a decade of hands-on experience in split and window units.",
		[]string{"Dhanmondi", "Mohammadpur", "Gulshan"}, 10,
		[]serviceSeed{
			{"ac-repair", "AC Inspection & Repair", "Diagnosis and repair for air conditioners that are noisy, leaking water or not cooling properly. Includes pressure check, electrical test and a written estimate before any part replacement.", 1500, 90, []string{"ac", "repair", "not cooling", "noise"}, "on_site"},
			{"ac-repair", "AC Master Servicing (Jet Wash)", "Complete jet-wash cleaning of indoor and outdoor units, filter and coil cleaning, drain line flush and cooling performance test.", 1800, 120, []string{"ac", "servicing", "cleaning", "jet wash"}, "on_site"},
			{"ac-repair", "AC Gas Refill", "Leak test and refrigerant top-up for split ACs (R22/R410A/R32). Price excludes gas cost, quoted after inspection.", 2500, 60, []string{"ac", "gas", "refill"}, "on_site"},
		},
		[]string{"quality", "professionalism"}, []string{"punctuality", "communication"}, 4.1},
	{"voltfix@demo.servicesphere.local", "Shirin Akter", "VoltFix Electricals", "Dhaka",
		"Licensed electrical team for homes and small offices: wiring, fittings, breaker panels and safety audits.",
		[]string{"Mirpur", "Uttara", "Banani"}, 7,
		[]serviceSeed{
			{"electrical", "Home Electrician Visit", "An electrician visit for faulty switches, sockets, ceiling fans, lights and minor wiring. First hour of labour included.", 800, 60, []string{"electrician", "switch", "fan", "light"}, "on_site"},
			{"electrical", "Full House Wiring Inspection", "Room-by-room inspection of wiring, earthing and breaker panel with a safety report and recommendations.", 3000, 180, []string{"wiring", "inspection", "safety"}, "on_site"},
		},
		[]string{"punctuality", "professionalism", "communication"}, []string{"price"}, 4.6},
	{"pipeline@demo.servicesphere.local", "Kamal Hossain", "PipeLine Plumbing Co.", "Dhaka",
		"Fast plumbing fixes: leaks, clogged drains, bathroom fittings and water pumps.",
		[]string{"Dhanmondi", "Lalmatia", "Mohammadpur"}, 12,
		[]serviceSeed{
			{"plumbing", "Leak & Pipe Repair", "Find and fix leaking pipes, taps and joints. Includes basic fittings; special parts quoted on site.", 900, 60, []string{"leak", "pipe", "tap"}, "on_site"},
			{"plumbing", "Drain Unclogging", "Clear blocked kitchen sinks, basins and floor drains with professional tools.", 1200, 60, []string{"drain", "clog", "sink"}, "on_site"},
			{"plumbing", "Water Pump Service", "Servicing and repair of household water pumps and motor connections.", 1600, 90, []string{"pump", "water", "motor"}, "on_site"},
		},
		[]string{"quality", "price"}, []string{"cleanliness"}, 4.3},
	{"sparkle@demo.servicesphere.local", "Nusrat Jahan", "Sparkle Home Cleaning", "Dhaka",
		"Trained cleaning crews with eco-friendly products for apartments and offices.",
		[]string{"Gulshan", "Banani", "Bashundhara"}, 5,
		[]serviceSeed{
			{"cleaning", "Apartment Deep Cleaning", "Top-to-bottom deep cleaning of a 2–3 bedroom apartment: floors, kitchen degreasing, bathroom descaling, windows and dusting.", 4500, 300, []string{"deep clean", "apartment", "kitchen", "bathroom"}, "on_site"},
			{"cleaning", "Sofa & Carpet Shampoo", "Shampoo and extraction cleaning for fabric sofas and carpets; dries within hours.", 2200, 120, []string{"sofa", "carpet", "shampoo"}, "on_site"},
		},
		[]string{"cleanliness", "communication"}, []string{"punctuality"}, 4.4},
	{"techmedic@demo.servicesphere.local", "Arif Chowdhury", "TechMedic Laptop Clinic", "Dhaka",
		"Component-level laptop and desktop repair with transparent diagnostics.",
		[]string{"Farmgate", "Elephant Road", "Dhanmondi"}, 8,
		[]serviceSeed{
			{"laptop-repair", "Laptop Overheating & Cooling Fix", "For laptops that get very hot, throttle or shut down: internal cleaning, fan service, thermal paste replacement and temperature stress test.", 1500, 90, []string{"laptop", "overheating", "fan", "thermal paste", "shutdown"}, "in_store"},
			{"laptop-repair", "Laptop Diagnostics & Repair", "Full hardware and software diagnosis for slow, crashing or non-booting laptops with a fixed-price repair quote.", 1000, 60, []string{"laptop", "diagnostics", "slow", "boot"}, "in_store"},
			{"laptop-repair", "SSD Upgrade & Data Transfer", "Replace your hard disk with an SSD and migrate your files and Windows installation.", 2000, 120, []string{"ssd", "upgrade", "data transfer"}, "in_store"},
		},
		[]string{"quality", "communication", "price"}, nil, 4.7},
	{"fixmyphone@demo.servicesphere.local", "Tanvir Ahmed", "FixMyPhone Express", "Chattogram",
		"Same-day phone screen and battery replacements with genuine-grade parts.",
		[]string{"Agrabad", "GEC", "Nasirabad"}, 6,
		[]serviceSeed{
			{"phone-repair", "Phone Screen Replacement", "Replacement of cracked or unresponsive smartphone screens. Price varies by model; quote confirmed before work.", 2500, 60, []string{"screen", "broken", "display"}, "in_store"},
			{"phone-repair", "Battery & Charging Port Repair", "Battery replacement and charging port cleaning or replacement for phones that drain fast or won't charge.", 1500, 45, []string{"battery", "charging"}, "in_store"},
		},
		[]string{"punctuality", "price"}, []string{"quality"}, 3.9},
	{"brightwall@demo.servicesphere.local", "Mizanur Rahman", "BrightWall Painters", "Chattogram",
		"Interior painting and damp-proofing with clean, careful crews.",
		[]string{"Khulshi", "Panchlaish"}, 9,
		[]serviceSeed{
			{"painting", "Room Painting (per room)", "Wall preparation, crack filling, primer and two coats of premium emulsion for one standard room.", 6000, 480, []string{"paint", "room", "wall"}, "on_site"},
			{"painting", "Damp & Waterproofing Treatment", "Treatment for damp walls and leaking roofs with waterproof coating.", 8000, 360, []string{"damp", "waterproofing", "roof"}, "on_site"},
		},
		[]string{"quality", "cleanliness"}, []string{"punctuality"}, 4.2},
	{"brainboost@demo.servicesphere.local", "Farhana Islam", "BrainBoost Tutors", "Dhaka",
		"University-graduate tutors for SSC/HSC and admission preparation, in person or online.",
		[]string{"Dhanmondi", "Mirpur", "Online"}, 4,
		[]serviceSeed{
			{"tutoring", "HSC Physics & Math Tutoring (per session)", "One-to-one exam-focused sessions with practice problems and progress notes for parents.", 1200, 90, []string{"tutor", "physics", "math", "hsc"}, "remote"},
			{"tutoring", "Spoken English Coaching", "Conversation practice, pronunciation and presentation skills for students and professionals.", 1000, 60, []string{"english", "spoken", "ielts"}, "remote"},
		},
		[]string{"communication", "professionalism"}, nil, 4.8},
}

var customers = []struct{ Email, Name, City string }{
	{"ayesha@demo.servicesphere.local", "Ayesha Rahman", "Dhaka"},
	{"imran@demo.servicesphere.local", "Imran Kabir", "Dhaka"},
	{"sadia@demo.servicesphere.local", "Sadia Noor", "Dhaka"},
	{"rafi@demo.servicesphere.local", "Rafi Hasan", "Chattogram"},
	{"maliha@demo.servicesphere.local", "Maliha Sultana", "Dhaka"},
	{"jubayer@demo.servicesphere.local", "Jubayer Alam", "Chattogram"},
	{"nabila@demo.servicesphere.local", "Nabila Karim", "Dhaka"},
	{"tahsin@demo.servicesphere.local", "Tahsin Reza", "Dhaka"},
}

// Review sentence fragments by aspect, used to compose realistic historical reviews.
var praise = map[string][]string{
	"quality":         {"The repair quality was excellent and it works perfectly now.", "Very skilled technician, fixed the problem properly.", "Great workmanship, solved the issue on the first visit."},
	"punctuality":     {"Arrived exactly on time.", "Very punctual and quick.", "Came on time and finished early."},
	"communication":   {"Explained everything clearly before starting.", "Kept me updated throughout, very polite.", "Good communication and friendly behaviour."},
	"price":           {"Fair price, no hidden charges.", "Reasonable price for the quality.", "Affordable and transparent pricing."},
	"cleanliness":     {"Left the place spotless.", "Very clean and tidy work.", "Cleaned up everything after the job."},
	"professionalism": {"Very professional and courteous.", "Professional team, highly recommended.", "Respectful and professional throughout."},
}

var complaints = map[string][]string{
	"quality":         {"The problem came back after two days.", "The repair was not done properly.", "Quality of work was poor."},
	"punctuality":     {"The technician arrived very late.", "Came two hours late without informing me.", "Late arrival again, had to wait a long time."},
	"communication":   {"Poor communication, did not answer my calls.", "Did not explain what was wrong.", "Rude when I asked questions."},
	"price":           {"Too expensive for what was done.", "Charged extra for parts without asking.", "Overpriced compared to others."},
	"cleanliness":     {"Left a mess behind.", "Did not clean up after the work.", "Dirty work area afterwards."},
	"professionalism": {"Unprofessional behaviour.", "Was on the phone the whole time.", "Not very professional."},
}
