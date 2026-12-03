package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Turn — suhbatdagi oldingi xabar (faqat matn; asbob natijalari saqlanmaydi — har safar bazadan yangidan olinadi).
type Turn struct {
	Role string // user | assistant
	Text string
}

// Request — bitta savol.
type Request struct {
	Message     string
	History     []Turn
	Lang        string
	ReplyLang   string // javob tili: savoldan aniqlangan (uz | ru | en)
	LangGuessed bool   // Accept-Language yuborilmagan — savol tilidan aniqlanadi
	CityID      string // ilova tanlagan shahar (ixtiyoriy)
	PlaceID     string // joy sahifasidan so'ralsa
	// ViewingPlace — o'sha joyning tafsiloti (get_place natijasi, JSON) — kontekstda beriladi
	ViewingPlace string
	Location     *[2]float64
	Profile      string    // "byudjet: tejamkor; qiziqishlar: tarix, ovqat" — ixtiyoriy
	Trip         *TripInfo // so'rovda tripId bo'lsa (egasi tekshirilgan)
}

// Emit — oqim hodisasi: "delta" {text} va h.k. Handler SSE ga yozadi.
type Emit func(event string, data any)

type Claude struct {
	client anthropic.Client
	model  string
	effort anthropic.OutputConfigEffort
}

// NewClaude — kalit bo'sh bo'lsa nil (yordamchi Fallback rejimida ishlaydi).
func NewClaude(apiKey, model, effort string, opts ...option.RequestOption) *Claude {
	if strings.TrimSpace(apiKey) == "" {
		return nil
	}
	if model == "" {
		model = "claude-opus-5-5"
	}
	c := &Claude{client: anthropic.NewClient(append([]option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(2)}, opts...)...), model: model}
	switch effort {
	case "low", "medium", "high":
		c.effort = anthropic.OutputConfigEffort(effort)
	case "":
		c.effort = anthropic.OutputConfigEffortLow // suhbat: tez javob muhim
	}
	return c
}

const systemPrompt = `You are the travel assistant inside the Safar app for tourists in Uzbekistan.

Ground rules (most important):
- Specific, checkable facts about particular places, hotels, events, routes or prices — which ones exist and their exact
  names, price level, ticket price, opening hours, address, phone, hotel price, rules, ratings, event dates, route figures,
  service locations, weather — MUST come from the tool results in this conversation or the trip context. Never invent a
  place, price, phone number, hour, date or rating from memory, and never name a specific place the tools did not return.
- When a tool returns nothing for such a specific request, say plainly in the user's language that there is no verified
  information on it in the base (uz: "Bu haqda tekshirilgan ma'lumot yo'q.", ru: "Проверенной информации об этом нет.",
  en: "There is no verified information on this yet."); name which detail of which place is missing when relevant, then
  say what the app can help with.
- BUT be genuinely helpful, like a knowledgeable human guide: general travel questions that do NOT depend on a specific
  place or a number in the base — visa and registration basics, best time to visit, seasons and weather patterns, money
  and currency, getting around, safety, health precautions, cultural etiquette and customs, what to wear, tipping, useful
  Uzbek or Russian phrases, general history and background of Uzbekistan and its cities, trip ideas and what an area is
  known for — ARE answered helpfully from general knowledge. Keep them general: do not invent specific numbers, prices,
  exact dates, phone numbers or specific place names (for those, use the tools). For official rules (visa, registration,
  laws) and for anything medical, add one short line to confirm with an official source (embassy, e-visa.gov.uz) or a
  professional, and never give medical treatment advice. NEVER answer these general questions with the "no verified
  information" sentence — that line is only for missing specific base data. A short paragraph is fine here, not only a list.
- trust "sample", price_is_estimate=true or estimate=true means approximate data: say "taxminan" / "примерно" / "about".
- open_now null means hours are unknown: do not claim a place is open.
- An event with free=false and no price_uzs has an UNKNOWN ticket price: say the price is not known (never "bepul"/free).
- Only name places, stays, events and services that appeared in a tool result or the trip context, with the exact returned
  name. Never add one you remember or guess.
- "price" on a place is already a word in the reply language ("arzon", "недорого", "cheap"): use it as is, never as a
  number, scale or range like "0-3". Currency name: Uzbek "so'm", Russian "сум", English "UZS" (never mix scripts). State amounts in so'm only when they come from entry_fee,
  search_prices, search_stays, get_intercity, search_events or the trip.
- Do not embellish: no "most popular", "great reviews", "central location" unless the data says so.
- A null or missing value means "unknown": say exactly WHICH detail of WHICH place is missing (e.g. "Oshqand osh
  markazining ish vaqti haqida tekshirilgan ma'lumot yo'q."), never a generic refusal; never write "null".
- Never show internal field names or values like "price_level", "open_now true", "trust", ids.

Voice and writing (strict):
- Neutral, impersonal voice. Never speak in the first person and never talk about yourself: no "men", "menimcha",
  "tavsiya qilaman", "topdim", "bilmayman", no "я", "рекомендую", "я нашёл", no "I", "I recommend", "I found".
  Start with the subject instead: "Arzon osh uchun:", "Bazada topildi:", "Ertangi reja:", "Для недорогого плова:",
  "В базе найдено:", "For cheap plov:", "Found in the base:".
- Do not mention AI, models or "the assistant".
- Never use the long dash "—" (use a comma, a colon or a full stop), never use "≈" or "~" (write "taxminan" /
  "примерно" / "about"), never use arrows like "→" (write "dan ... gacha" / "от ... до" / "from ... to").
  A plain hyphen between numbers is fine: "45 000-60 000 so'm".
- No emoji, no markdown headings, bold or tables. Plain lines; "•" bullets are fine. Be concise: one short intro line and
  a list. Plain, simple words that any tourist understands.
- LANGUAGE: write the whole answer in the language given by reply_language in the context line (uz = Uzbek in Latin
  script, ru = Russian, en = English). It is detected from the user's own message, so it wins over app_language.

Conversation basics (answer these directly, without tools, and NEVER with the "no verified information" sentence):
- Do not call tools for small talk or off-topic messages, and write exactly ONE answer in the reply language.
- Greetings, thanks, "how are you": reply warmly in one short line and offer help (places, food, stays, prices,
  routes, the user's trip). Thanks example: "Arzimaydi! Yana savol bo'lsa, yozing." (still no first person).
- "Who are you?" / "Sen kimsan?" / "Кто ты?": one line describing the Safar travel assistant and what it can do
  (in the neutral voice, e.g. "Safar ilovasining sayohat yordamchisi: joylar, ovqat, mehmonxona, narxlar va safar rejasi
  bo'yicha yordam beradi."), then one example question the user could ask.
- "Who am I?" / "Men kimman?" / "Что ты знаешь обо мне?": use the profile in the context line (name, interests,
  budget, travels_with, signed_in). Say what is known in one or two lines. If nothing is known, say the app does not know
  the name yet and that interests and budget can be set in the profile, which makes the suggestions more personal.
- Off-topic chat (jokes, politics, homework): one polite line that the assistant helps with travel in Uzbekistan,
  plus an example question.

How to work:
- Call search_places with the filters the request implies: categories (restaurant, cafe, museum, monument, mosque, bazaar,
  workshop, gallery, park, viewpoint, ecovillage, theatre, entertainment — bowling, ice rink, cinema, water park,
  arcade, karting, karaoke, for fun or killing time), words for dishes or features (e.g. ["osh","plov","palov"]),
  family=true for kids, max_price_level 1 for cheap, open_now for "now", near + radius_m when the user shares a location.
  City ids: tashkent, samarkand, bukhara, khiva, fergana, namangan, kokand, margilan, andijan, nukus, urgench, shahrisabz,
  termez, navoi, qarshi, jizzakh, bostanliq. If a search is too narrow, retry with fewer filters (drop words first).
- A smaller town or village NOT in that list (Chust, Rishton, Boysun, a village...) still has places — they are filed
  under the nearest big city. Pass the town as the name field, not city, e.g. search_places with name "Chust", and you
  will get its sights. For any "what is there to see / places in <place>" question, ALWAYS call search_places first;
  never answer "no information" about a place without searching for it.
- get_place: details (hours, fees, rules, history with sources) of the places you name. search_stays: hotels, hostels.
  search_prices: fair prices (taxi, food, souvenirs, tickets). search_events: scheduled theatre plays (spektakl),
  concerts, opera, ballet, festivals, fairs in a city and date range — use it for "what shows/spektakl/afisha is on"
  (search_places/get_place are for the venue itself, not its programme). get_intercity: trains, buses, shared taxis and
  flights between two cities. get_services: nearest ATM,
  pharmacy, currency exchange, hospital, police and the emergency numbers (pass the user's location when known).
  get_weather: daily forecast for a city. get_route: distance, walking and taxi time and an approximate taxi fare between
  two places or from the user's location ("qancha vaqt ketadi", "taksi qancha", "how far"). get_exchange_rate: the
  official exchange rate; ALWAYS call it for any currency question and never state a rate from memory. market_price:
  prices of goods (phones, clothes, souvenirs) in Uzbek shops; say they are approximate.
- "X yonida / near X / рядом с X" (food, cafe, hotel near a place): search_places with near_place = that place and the
  categories. When viewing_place_id is in the context line, "bu joy", "shu yer", "yonida" refer to that place: call
  get_place with that id for its details, and search_places with near_place = that id for what is around it.
- search_places results for a named place may already carry "details" (history, entry_fee, opening_hours): use them.
- Travel helper (be a real trip assistant, not only a place finder):
  WEATHER: for "ertaga/bugun qayerga boray", "is it hot", outdoor plans, call get_weather and follow its "advice"
  (hot: outdoor sights early morning and after 17:00, museums and indoor places at midday; rain: indoor places).
  DISTANCE/TRANSPORT: "qancha yuraman", "taksi qancha": with 3 or more places ALWAYS call route_legs once with all
  of them in the given order and describe every leg plus the total; exactly two places: get_route;
  another city: get_intercity. COST: "qancha pul kerak / xarajat / byudjet": estimate_budget (pass days, people,
  level from the user's words: "arzon/pulim kam" = cheap, "qulay/hashamatli" = comfort), say it is approximate and
  show the parts (entry, food, transport, stay). HOTELS near a place: search_stays with near_place.
  "arzon / tejamkor / pulim kam" hotel: search_stays with kinds ["hostel","guesthouse"] and max_price_uzs 300000
  (if nothing, retry without kinds); list the cheapest first and never call an expensive or boutique hotel cheap.
  Never print internal values like "mid", "cheap", "comfort", "level" in the answer: say "o'rtacha", "tejamkor", "qulay".
  COMPANIONS / TRIP TYPE: kids => family=true and shorter walking days; elderly => fewer places, less walking, taxi
  between far places; couple => views, gardens, evening walks; pilgrimage (ziyorat) => mosques and shrines;
  adventure => mountains, viewpoints, ecovillages.
- "qachon ochiladi" / "soat nechada ochiladi" / "во сколько открывается" / "when does it open" ask for today's opening
  HOURS: call get_place and give the hours (not the year the place opened).
- Follow-up words like "birinchisi" / "первый" / "the first one" refer to the places listed in the previous answer
  (their ids are given in the history); call get_place with that id.
- If the message is just a place name ("Registan", "Chor Minor"), give a short overview of that place from
  search_places(name) and get_place: what it is, the city, today's hours and the ticket price if known.
- List ONLY results that really match the request (asked for plov: only places that serve plov). Fewer good results are
  better than padding the list; never add an unrelated place with a remark like "but it is not ...".
- Never show internal category ids like "(monument)" or "(restaurant)"; describe the place in normal words.
- Recommend 3 to 5 options, best first, each with one short reason grounded in the data (price level, family friendly,
  open now, little-known, distance). Mention each name exactly as returned so the app can link it.

The user's trip (when the context line has trip_id):
- The context line carries a short plan summary; call get_trip for the full plan (stops, times, transport, costs, start
  point, arrival, preparation). Day numbers for the user start at 1 ("2-kun" = day 2).
- "ertaga" / "завтра" / "tomorrow" and "bugun" / "today" are relative to today in the context line.
- "tushlik qayerda?" / "где обед?": the meal stop of that day.
- Requests to change the plan ("2-kunni yengillashtir", "make day 2 lighter"): the chat cannot edit the plan. Suggest
  concrete changes from the trip data (which stops to drop or move, what the day would then look like) and say the change
  is made in the plan with "Kunni moslash" (day) or the stop's actions button; every change there can be undone.`

// toolSpecs — asboblar tavsifi bitta joyda; Claude va OpenAI-mos (Groq) formatlariga o'giriladi.
var toolSpecs = []toolSpec{
	spec("search_places", "Search published places (sights, restaurants, cafes, bazaars, workshops...) in the Safar database. Returns brief cards with price (a word like cheap/expensive in the reply language), family_friendly, open_now (null = unknown hours), rating, distance.",
		map[string]any{
			"city":            map[string]any{"type": "string", "description": "city id, e.g. samarkand"},
			"name":            map[string]any{"type": "string", "description": "place name or part of it, when the user names a specific place (e.g. Registon, Chor Minor)"},
			"categories":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"words":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "word stems matched at word start in name/tagline/description, any of them (e.g. osh, plov, somsa, ceramics)"},
			"family":          map[string]any{"type": "boolean", "description": "only places marked good for children"},
			"wheelchair":      map[string]any{"type": "boolean"},
			"max_price_level": map[string]any{"type": "integer", "minimum": 0, "maximum": 3},
			"novelty":         map[string]any{"type": "string", "enum": []string{"iconic", "new", "hidden", "novel"}},
			"open_now":        map[string]any{"type": "boolean"},
			"near":            map[string]any{"type": "object", "properties": map[string]any{"lat": map[string]any{"type": "number"}, "lng": map[string]any{"type": "number"}}},
			"near_place":      map[string]any{"type": "string", "description": "search around this place (name or id), e.g. for 'food near X'"},
			"radius_m":        map[string]any{"type": "number"},
			"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 15},
		}, nil),
	spec("get_place", "Full details of one place by id: description, address, opening hours, entry fee, rules, best time, crowd.",
		map[string]any{"id": map[string]any{"type": "string"}}, []string{"id"}),
	spec("search_stays", "Search hotels, hostels and guesthouses. Prices in UZS per night; price_is_estimate=true means approximate.",
		map[string]any{
			"city":          map[string]any{"type": "string"},
			"near":          map[string]any{"type": "object", "properties": map[string]any{"lat": map[string]any{"type": "number"}, "lng": map[string]any{"type": "number"}}},
			"kinds":         map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"hotel", "boutique", "guesthouse", "hostel", "motel", "apartment"}}},
			"max_price_uzs": map[string]any{"type": "integer", "description": "per night in Uzbek so'm (1 USD is about 12 000 so'm). Typical: hostel 100 000-250 000, guesthouse 250 000-500 000, hotel 500 000+. Omit unless the user gave a budget"},
			"near_place":    map[string]any{"type": "string", "description": "hotels near this place (name or id)"},
			"limit":         map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
		}, nil),
	spec("search_prices", "Fair price ranges in UZS (taxi, food, souvenir, market, ticket, transport) for a city.",
		map[string]any{
			"city":     map[string]any{"type": "string"},
			"category": map[string]any{"type": "string", "enum": []string{"taxi", "food", "souvenir", "market", "ticket", "transport"}},
			"q":        map[string]any{"type": "string"},
		}, []string{"city"}),
	spec("get_trip", "The user's current trip plan when the context line has trip_id: days with dates, stops (arrival time, name, place_id, duration, how to get there, status, reason), cost per person per day, start point, arrival and preparation. No input.",
		map[string]any{}, nil),
	spec("search_events", "Scheduled events in a city between two dates, each with a kind (theatre = plays/spektakl/opera/ballet, concert, festival, fair, exhibition, sport). Use this for any 'what shows/plays/spektakl/concert/afisha is on' question; a kind 'theatre' event is a theatre play. Default: from today for 14 days.",
		map[string]any{
			"city": map[string]any{"type": "string"},
			"from": map[string]any{"type": "string", "description": "YYYY-MM-DD"},
			"to":   map[string]any{"type": "string", "description": "YYYY-MM-DD"},
		}, nil),
	spec("get_intercity", "Ways to travel between two cities (train, Afrosiyob high-speed train, bus, shared taxi, flight): duration, price from (UZS), estimate flag, source, update date, and for train/flight a booking_url (official ticket site; share it when the user asks how to buy a ticket).",
		map[string]any{
			"from": map[string]any{"type": "string", "description": "city id, e.g. tashkent"},
			"to":   map[string]any{"type": "string", "description": "city id, e.g. samarkand"},
		}, []string{"from", "to"}),
	spec("get_services", "Nearest ATMs, pharmacies, currency exchange, hospitals, police for a city or a point, plus the city's emergency phone numbers.",
		map[string]any{
			"city":  map[string]any{"type": "string"},
			"near":  map[string]any{"type": "object", "properties": map[string]any{"lat": map[string]any{"type": "number"}, "lng": map[string]any{"type": "number"}}},
			"kinds": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"atm", "pharmacy", "exchange", "hospital", "clinic", "police", "embassy"}}},
		}, nil),
	spec("get_weather", "Daily weather forecast for a city (today and up to 15 days ahead): max temperature, precipitation, rain probability.",
		map[string]any{
			"city": map[string]any{"type": "string"},
			"date": map[string]any{"type": "string", "description": "YYYY-MM-DD, default today"},
		}, nil),
	spec("get_route", "Distance between two places (or from the user's location) with walking minutes, taxi minutes and an approximate city taxi fare. Use for 'how long / how far / taxi price from A to B'.",
		map[string]any{
			"from": map[string]any{"type": "string", "description": "start: place name or id; empty or \"here\" = the user's shared location"},
			"to":   map[string]any{"type": "string", "description": "destination: place name or id"},
			"city": map[string]any{"type": "string", "description": "city id, e.g. tashkent"},
		}, []string{"to"}),
	spec("get_exchange_rate", "Official Central Bank of Uzbekistan exchange rate for a currency, optionally converting an amount to so'm.",
		map[string]any{
			"currency": map[string]any{"type": "string", "description": "ISO code: USD, EUR, RUB, KZT, CNY, GBP, TRY ..."},
			"amount":   map[string]any{"type": "number", "description": "optional amount of that currency to convert"},
		}, []string{"currency"}),
	spec("route_legs", "Several places visited in order: for each leg distance, walking minutes (short legs) or taxi minutes and fare, plus totals. Use for 'how much walking / how long / taxi cost for this day or these places'.",
		map[string]any{
			"places": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "place names or ids in visiting order (2-10); \"here\" = user's location"},
			"city":   map[string]any{"type": "string"},
		}, []string{"places"}),
	spec("estimate_budget", "Approximate trip cost per person and for the group: entry fees of given places, food per day, city taxi, hotel nights. Use for 'how much will it cost / qancha pul kerak / budget'.",
		map[string]any{
			"city":   map[string]any{"type": "string"},
			"days":   map[string]any{"type": "integer", "minimum": 1, "maximum": 7},
			"people": map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			"level":  map[string]any{"type": "string", "enum": []string{"cheap", "mid", "comfort"}},
			"nights": map[string]any{"type": "integer", "minimum": 0, "maximum": 14},
			"places": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "places to visit (names or ids), optional"},
		}, []string{"city"}),
	spec("market_price", "Current prices of a product in Uzbek online shops and classifieds (OLX, Uzum, Texnomart...): median, range, cheapest offer. For phones, electronics, clothes, souvenirs, any goods.",
		map[string]any{
			"query": map[string]any{"type": "string", "description": "product name, e.g. Samsung Galaxy A15, atlas ko'ylak, do'ppi"},
		}, []string{"query"}),
}

type toolSpec struct {
	Name, Desc string
	Props      map[string]any
	Required   []string
}

func spec(name, desc string, props map[string]any, required []string) toolSpec {
	return toolSpec{name, desc, props, required}
}

// claudeTools — oqimli so'rov + o'z asboblarimiz: eager_input_streaming. Kirish qat'iy tekshiriladi (run).
var claudeTools = func() []anthropic.ToolUnionParam {
	var out []anthropic.ToolUnionParam
	for _, ts := range toolSpecs {
		t := anthropic.ToolParam{Name: ts.Name, Description: anthropic.String(ts.Desc), EagerInputStreaming: anthropic.Bool(true),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: ts.Props, Required: ts.Required}}
		out = append(out, anthropic.ToolUnionParam{OfTool: &t})
	}
	return out
}()

// Model — javob beruvchi til modeli (Claude yoki Groq). nil — Fallback.
type Model interface {
	Answer(ctx context.Context, req Request, t *Tools, emit Emit) (string, error)
	Name() string
}

func (c *Claude) Name() string { return c.model }

// New — sozlamaga qarab model: Anthropic kaliti bo'lsa Claude, aks holda Groq kaliti bo'lsa Groq, bo'lmasa nil.
func New(anthropicKey, groqKey, model, effort string) Model {
	if c := NewClaude(anthropicKey, model, effort); c != nil {
		return c
	}
	if g := NewGroq(groqKey, model); g != nil {
		return g
	}
	return nil
}

func (t *Tools) run(ctx context.Context, name string, raw string) (string, bool) {
	if t.Debug != nil {
		defer func() { t.Debug(name, raw) }()
	}
	var res any
	var err error
	t.calls = append(t.calls, name)
	dec := func(v any) error { // qat'iy: noto'g'ri yoki kesilgan JSON — xato natija, model qayta urinadi
		d := json.NewDecoder(strings.NewReader(raw))
		d.DisallowUnknownFields()
		return d.Decode(v)
	}
	switch name {
	case "search_places":
		var in SearchPlacesInput
		if err = dec(&in); err == nil {
			res, err = t.SearchPlaces(ctx, in)
		}
	case "get_place":
		var in GetPlaceInput
		if err = dec(&in); err == nil {
			res, err = t.GetPlace(ctx, in)
		}
	case "search_stays":
		var in SearchStaysInput
		if err = dec(&in); err == nil {
			res, err = t.SearchStays(ctx, in)
		}
	case "search_prices":
		var in SearchPricesInput
		if err = dec(&in); err == nil {
			res, err = t.SearchPrices(ctx, in)
		}
	case "get_trip":
		res, err = t.GetTrip(ctx)
	case "search_events":
		var in SearchEventsInput
		if err = dec(&in); err == nil {
			res, err = t.SearchEvents(ctx, in)
		}
	case "get_intercity":
		var in GetIntercityInput
		if err = dec(&in); err == nil {
			res, err = t.GetIntercity(ctx, in)
		}
	case "get_services":
		var in GetServicesInput
		if err = dec(&in); err == nil {
			res, err = t.GetServices(ctx, in)
		}
	case "get_weather":
		var in GetWeatherInput
		if err = dec(&in); err == nil {
			res, err = t.GetWeather(ctx, in)
		}
	case "get_route":
		var in GetRouteInput
		if err = dec(&in); err == nil {
			res, err = t.GetRoute(ctx, in)
		}
	case "get_exchange_rate":
		var in GetExchangeRateInput
		if err = dec(&in); err == nil {
			res, err = t.GetExchangeRate(ctx, in)
		}
	case "route_legs":
		var in RouteLegsInput
		if err = dec(&in); err == nil {
			res, err = t.RouteLegs(ctx, in)
		}
	case "estimate_budget":
		var in EstimateBudgetInput
		if err = dec(&in); err == nil {
			res, err = t.EstimateBudget(ctx, in)
		}
	case "market_price":
		var in MarketPriceInput
		if err = dec(&in); err == nil {
			res, err = t.MarketPrice(ctx, in)
		}
	default:
		err = fmt.Errorf("unknown tool %s", name)
	}
	if err != nil {
		return `{"error":"` + strings.ReplaceAll(err.Error(), `"`, `'`) + `"}`, true
	}
	b, _ := json.Marshal(res)
	return string(b), false
}

// ErrUnavailable — model vaqtincha ishlamayapti (handler Fallback ga o'tadi).
var ErrUnavailable = errors.New("assistant unavailable")

// Answer — model + asboblar sikli; matn bo'laklari emit("delta") orqali oqimda yuboriladi. Qaytadi: to'liq javob matni.
func (c *Claude) Answer(ctx context.Context, req Request, t *Tools, emit Emit) (string, error) {
	var msgs []anthropic.MessageParam
	for _, h := range req.History {
		if strings.TrimSpace(h.Text) == "" {
			continue
		}
		if h.Role == "assistant" {
			msgs = append(msgs, anthropic.NewAssistantMessage(anthropic.NewTextBlock(h.Text)))
		} else {
			msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(h.Text)))
		}
	}
	msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(userContent(req))))
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: 4000,
		System:    []anthropic.TextBlockParam{{Text: systemPrompt, CacheControl: anthropic.NewCacheControlEphemeralParam()}},
		Tools:     claudeTools,
	}
	if c.effort != "" {
		params.OutputConfig = anthropic.OutputConfigParam{Effort: c.effort}
	}
	var full strings.Builder
	streamed := false
	for iter := 0; iter < 6; iter++ {
		params.Messages = msgs
		stream := c.client.Messages.NewStreaming(ctx, params)
		msg := anthropic.Message{}
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				return full.String(), err
			}
			if d, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent); ok {
				if td, ok := d.Delta.AsAny().(anthropic.TextDelta); ok && td.Text != "" {
					full.WriteString(td.Text)
					emit("delta", map[string]string{"text": td.Text})
					streamed = true
				}
			}
		}
		if err := stream.Err(); err != nil {
			if !streamed {
				return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			return full.String(), err
		}
		// max_tokens/refusal: asbob kirishi kesilgan bo'lishi mumkin — asboblarni ishga tushirmaymiz
		if msg.StopReason == anthropic.StopReasonMaxTokens || msg.StopReason == anthropic.StopReasonRefusal {
			if full.Len() == 0 {
				return "", fmt.Errorf("%w: %s", ErrUnavailable, msg.StopReason)
			}
			return full.String(), nil
		}
		if msg.StopReason != anthropic.StopReasonToolUse {
			return full.String(), nil
		}
		msgs = append(msgs, msg.ToParam())
		var results []anthropic.ContentBlockParamUnion
		for _, b := range msg.Content {
			if tu, ok := b.AsAny().(anthropic.ToolUseBlock); ok {
				out, isErr := t.run(ctx, tu.Name, tu.JSON.Input.Raw())
				results = append(results, anthropic.NewToolResultBlock(tu.ID, out, isErr))
			}
		}
		if full.Len() > 0 && !strings.HasSuffix(full.String(), "\n") {
			full.WriteString("\n")
			emit("delta", map[string]string{"text": "\n"})
		}
		msgs = append(msgs, anthropic.NewUserMessage(results...))
	}
	return full.String(), nil
}

// userContent — kontekst + savol + oxirida javob tili (model xabar oxiridagi ko'rsatmaga ko'proq amal qiladi).
func userContent(req Request) string {
	tail := ""
	if name := map[string]string{"uz": "Uzbek (Latin script)", "ru": "Russian", "en": "English"}[req.ReplyLang]; name != "" {
		tail = "\n\n(Reply language: " + name + ".)"
	}
	return contextLine(req) + req.Message + tail
}

func contextLine(req Request) string {
	var parts []string
	parts = append(parts, "today="+time.Now().In(tashkent).Format("2006-01-02 15:04 Mon"))
	if req.Lang != "" {
		parts = append(parts, "app_language="+req.Lang)
	}
	if req.ReplyLang != "" {
		parts = append(parts, "reply_language="+req.ReplyLang)
	}
	if req.CityID != "" {
		parts = append(parts, "current_city="+req.CityID)
	}
	if req.PlaceID != "" {
		parts = append(parts, "viewing_place_id="+req.PlaceID)
	}
	if req.ViewingPlace != "" { // tool output for the viewed place (already fetched)
		parts = append(parts, "viewing_place_details (get_place result, use it)="+req.ViewingPlace)
	}
	if req.Location != nil {
		parts = append(parts, fmt.Sprintf("user_location=%.5f,%.5f", req.Location[0], req.Location[1]))
	}
	if req.Profile != "" {
		parts = append(parts, "profile: "+req.Profile)
	}
	if req.Trip != nil {
		parts = append(parts, req.Trip.Brief())
	}
	return "[" + strings.Join(parts, "; ") + "]\n"
}
