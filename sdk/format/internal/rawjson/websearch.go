package rawjson

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/sdk/llm"
)

var CountryCodes = map[string]struct{}{
	"AD": {}, "AE": {}, "AF": {}, "AG": {}, "AI": {}, "AL": {}, "AM": {}, "AO": {}, "AQ": {}, "AR": {},
	"AS": {}, "AT": {}, "AU": {}, "AW": {}, "AX": {}, "AZ": {}, "BA": {}, "BB": {}, "BD": {}, "BE": {},
	"BF": {}, "BG": {}, "BH": {}, "BI": {}, "BJ": {}, "BL": {}, "BM": {}, "BN": {}, "BO": {}, "BQ": {},
	"BR": {}, "BS": {}, "BT": {}, "BV": {}, "BW": {}, "BY": {}, "BZ": {}, "CA": {}, "CC": {}, "CD": {},
	"CF": {}, "CG": {}, "CH": {}, "CI": {}, "CK": {}, "CL": {}, "CM": {}, "CN": {}, "CO": {}, "CR": {},
	"CU": {}, "CV": {}, "CW": {}, "CX": {}, "CY": {}, "CZ": {}, "DE": {}, "DJ": {}, "DK": {}, "DM": {},
	"DO": {}, "DZ": {}, "EC": {}, "EE": {}, "EG": {}, "EH": {}, "ER": {}, "ES": {}, "ET": {}, "FI": {},
	"FJ": {}, "FK": {}, "FM": {}, "FO": {}, "FR": {}, "GA": {}, "GB": {}, "GD": {}, "GE": {}, "GF": {},
	"GG": {}, "GH": {}, "GI": {}, "GL": {}, "GM": {}, "GN": {}, "GP": {}, "GQ": {}, "GR": {}, "GS": {},
	"GT": {}, "GU": {}, "GW": {}, "GY": {}, "HK": {}, "HM": {}, "HN": {}, "HR": {}, "HT": {}, "HU": {},
	"ID": {}, "IE": {}, "IL": {}, "IM": {}, "IN": {}, "IO": {}, "IQ": {}, "IR": {}, "IS": {}, "IT": {},
	"JE": {}, "JM": {}, "JO": {}, "JP": {}, "KE": {}, "KG": {}, "KH": {}, "KI": {}, "KM": {}, "KN": {},
	"KP": {}, "KR": {}, "KW": {}, "KY": {}, "KZ": {}, "LA": {}, "LB": {}, "LC": {}, "LI": {}, "LK": {},
	"LR": {}, "LS": {}, "LT": {}, "LU": {}, "LV": {}, "LY": {}, "MA": {}, "MC": {}, "MD": {}, "ME": {},
	"MF": {}, "MG": {}, "MH": {}, "MK": {}, "ML": {}, "MM": {}, "MN": {}, "MO": {}, "MP": {}, "MQ": {},
	"MR": {}, "MS": {}, "MT": {}, "MU": {}, "MV": {}, "MW": {}, "MX": {}, "MY": {}, "MZ": {}, "NA": {},
	"NC": {}, "NE": {}, "NF": {}, "NG": {}, "NI": {}, "NL": {}, "NO": {}, "NP": {}, "NR": {}, "NU": {},
	"NZ": {}, "OM": {}, "PA": {}, "PE": {}, "PF": {}, "PG": {}, "PH": {}, "PK": {}, "PL": {}, "PM": {},
	"PN": {}, "PR": {}, "PS": {}, "PT": {}, "PW": {}, "PY": {}, "QA": {}, "RE": {}, "RO": {}, "RS": {},
	"RU": {}, "RW": {}, "SA": {}, "SB": {}, "SC": {}, "SD": {}, "SE": {}, "SG": {}, "SH": {}, "SI": {},
	"SJ": {}, "SK": {}, "SL": {}, "SM": {}, "SN": {}, "SO": {}, "SR": {}, "SS": {}, "ST": {}, "SV": {},
	"SX": {}, "SY": {}, "SZ": {}, "TC": {}, "TD": {}, "TF": {}, "TG": {}, "TH": {}, "TJ": {}, "TK": {},
	"TL": {}, "TM": {}, "TN": {}, "TO": {}, "TR": {}, "TT": {}, "TV": {}, "TW": {}, "TZ": {}, "UA": {},
	"UG": {}, "UM": {}, "US": {}, "UY": {}, "UZ": {}, "VA": {}, "VC": {}, "VE": {}, "VG": {}, "VI": {},
	"VN": {}, "VU": {}, "WF": {}, "WS": {}, "YE": {}, "YT": {}, "ZA": {}, "ZM": {}, "ZW": {},
}

func IsCountryCode(s string) bool {
	_, ok := CountryCodes[s]
	return ok
}

type WebSearchCarried struct {
	MaxUses           bool
	AllowedDomains    bool
	BlockedDomains    bool
	UserLocation      bool
	RawUserLocation   bool
	SearchContextSize bool
}

func WebSearchLosses(t llm.Tool, fallbackPath, target string, carried WebSearchCarried) []llm.Loss {
	p := toolPath(t, fallbackPath)
	return toolLosses(target+" web search", webSearchLost(t, p, carried))
}

func webSearchLost(t llm.Tool, p string, carried WebSearchCarried) []string {
	location := func(rules fieldRules) fieldRule {
		return func(v json.RawMessage, path string) []string {
			switch m := Object(v); {
			case !carried.UserLocation:
				return []string{path}
			case carried.RawUserLocation || m == nil:
				return nil
			default:
				return rules.lost(m, path)
			}
		}
	}
	place := fieldRules{"country": keptIfString(isCountryOrEmpty), "city": kept, "region": kept, "timezone": kept}
	flatPlace := place.with("type", keptIfString(isApproximateOrEmpty))
	domains := fieldRules{
		"allowed_domains": keptIf(carried.AllowedDomains, isEmptyArray),
		"blocked_domains": keptIf(carried.BlockedDomains, isEmptyArray),
	}
	contextSize := keptIf(carried.SearchContextSize, isEmptyString)
	if m, format := originObject(t); m != nil {
		switch format {
		case llm.FormatAnthropicMessages:
			return fieldRules{
				"type": kept, "name": kept,
				"max_uses":        keptIf(carried.MaxUses, never),
				"allowed_domains": domains["allowed_domains"],
				"blocked_domains": domains["blocked_domains"],
				"user_location":   location(flatPlace),
			}.lost(m, p)
		case llm.FormatOpenAIResponses:
			return fieldRules{
				"type": kept, "name": kept,
				"external_web_access": keptIf(false, isTrue),
				"max_uses":            keptIf(carried.MaxUses, never),
				"search_context_size": contextSize,
				"filters":             domains.object,
				"user_location":       location(flatPlace),
			}.lost(m, p)
		case llm.FormatOpenAIChat:
			return fieldRules{
				"search_context_size": contextSize,
				"user_location":       location(flatPlace.with("approximate", place.object)),
			}.lost(m, p)
		case llm.FormatGeminiGenerate:
			return fieldRules{"googleSearch": fieldsAt(p)}.lost(m, p)
		}
	}

	ws := t.WebSearch
	if ws == nil {
		return nil
	}
	var lost []string
	lose := func(is bool, field string) {
		if is {
			lost = append(lost, Join(p, field))
		}
	}
	lose(ws.MaxUses != nil && !carried.MaxUses, "max_uses")
	lose(len(ws.AllowedDomains) > 0 && !carried.AllowedDomains, "allowed_domains")
	lose(len(ws.BlockedDomains) > 0 && !carried.BlockedDomains, "blocked_domains")
	if l := ws.UserLocation; l != nil {
		lose(!carried.UserLocation, "user_location")
		reads := carried.UserLocation && !carried.RawUserLocation
		lose(reads && !isApproximateOrEmpty(l.Type), "user_location.type")
		lose(reads && !isCountryOrEmpty(l.Country), "user_location.country")
	}
	lose(ws.SearchContextSize != "" && !carried.SearchContextSize, "search_context_size")
	return lost
}
