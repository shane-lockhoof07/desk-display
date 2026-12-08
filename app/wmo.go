package main

import "io"

// Icon kinds drawn by icons.go.
const (
	iconClear   = "clear"
	iconPartly  = "partly"
	iconCloudy  = "cloudy"
	iconFog     = "fog"
	iconDrizzle = "drizzle"
	iconRain    = "rain"
	iconSnow    = "snow"
	iconStorm   = "storm"
)

// describeWMO maps a WMO weather code (as used by Open-Meteo) to a short label and an icon kind.
func describeWMO(code int) (label, icon string) {
	switch code {
	case 0:
		return "Clear", iconClear
	case 1:
		return "Mostly clear", iconClear
	case 2:
		return "Partly cloudy", iconPartly
	case 3:
		return "Overcast", iconCloudy
	case 45, 48:
		return "Fog", iconFog
	case 51, 53, 55:
		return "Drizzle", iconDrizzle
	case 56, 57:
		return "Freezing drizzle", iconDrizzle
	case 61:
		return "Light rain", iconRain
	case 63:
		return "Rain", iconRain
	case 65:
		return "Heavy rain", iconRain
	case 66, 67:
		return "Freezing rain", iconRain
	case 71:
		return "Light snow", iconSnow
	case 73:
		return "Snow", iconSnow
	case 75:
		return "Heavy snow", iconSnow
	case 77:
		return "Snow grains", iconSnow
	case 80:
		return "Showers", iconRain
	case 81:
		return "Rain showers", iconRain
	case 82:
		return "Heavy showers", iconRain
	case 85, 86:
		return "Snow showers", iconSnow
	case 95:
		return "Thunderstorm", iconStorm
	case 96, 99:
		return "Storm, hail", iconStorm
	}
	return "Unknown", iconCloudy
}

// ioCopyLimit copies at most limit bytes, so a bad upstream cannot exhaust memory.
func ioCopyLimit(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	return io.Copy(dst, io.LimitReader(src, limit))
}
