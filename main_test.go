package main

import (
	"testing"
)

func TestFormatCurrentWeather(t *testing.T) {
	data := &WttrResponse{
		CurrentCondition: []CurrentCondition{
			{
				TempC:       "22",
				FeelsLikeC:  "20",
				WeatherDesc: []WeatherDesc{{Value: "Partly cloudy"}},
				Windspeed:   "15",
				Winddir:     "NNE",
				Humidity:    "65",
				Visibility:  "10",
				UVIndex:     "5",
				Pressure:    "1013",
			},
		},
	}
	result := formatCurrentWeather(data, "Beijing")
	if result == "" {
		t.Fatal("empty result")
	}
	if !contains(result, "Beijing") {
		t.Error("missing city name")
	}
	if !contains(result, "22°C") {
		t.Error("missing temperature")
	}
	if !contains(result, "Partly cloudy") {
		t.Error("missing weather description")
	}
}

func TestFormatForecast(t *testing.T) {
	data := &WttrResponse{
		Weather: []WeatherDay{
			{Date: "2026-06-22", MaxTempC: "25", MinTempC: "18", Hourly: []Hourly{{}, {}, {}, {}, {WeatherDesc: []WeatherDesc{{Value: "Sunny"}}}}},
			{Date: "2026-06-23", MaxTempC: "23", MinTempC: "16", Hourly: []Hourly{{}, {}, {}, {}, {WeatherDesc: []WeatherDesc{{Value: "Light rain"}}}}},
			{Date: "2026-06-24", MaxTempC: "27", MinTempC: "19", Hourly: []Hourly{{}, {}, {}, {}, {WeatherDesc: []WeatherDesc{{Value: "Clear"}}}}},
		},
	}
	result := formatForecast(data, "Beijing", 2)
	if !contains(result, "Beijing") {
		t.Error("missing city name")
	}
	if !contains(result, "25") {
		t.Error("missing max temp")
	}
	if !contains(result, "Sunny") {
		t.Error("missing Sunny")
	}
	if contains(result, "2026-06-24") {
		t.Error("day 3 should not appear for days=2")
	}
}

func TestFormatCurrentWeatherEmpty(t *testing.T) {
	result := formatCurrentWeather(&WttrResponse{}, "Unknown")
	if result == "" {
		t.Fatal("should return error message for empty data")
	}
	if !contains(result, "无法解析") {
		t.Error("missing error message")
	}
}

func TestFormatForecastEmpty(t *testing.T) {
	result := formatForecast(&WttrResponse{}, "Unknown", 3)
	if result == "" {
		t.Fatal("should return error message for empty data")
	}
	if !contains(result, "无法解析") {
		t.Error("missing error message")
	}
}

func TestFormatAirQuality(t *testing.T) {
	data := &AQResponse{
		Current: AQCurrent{
			EuropeanAQI:     35,
			PM25:            12.5,
			PM10:            25.0,
			NitrogenDioxide: 30.0,
			SulphurDioxide:  5.0,
			Ozone:           60.0,
		},
	}
	result := formatAirQuality(data, "Beijing")
	if !contains(result, "Beijing") {
		t.Error("missing city name")
	}
	if !contains(result, "35") {
		t.Error("missing AQI")
	}
	if !contains(result, "中等") {
		t.Error("missing level label")
	}
}

func TestFormatAirQualityLevels(t *testing.T) {
	tests := []struct {
		aqi   float64
		label string
	}{
		{10, "好"},
		{30, "中等"},
		{50, "对敏感人群不健康"},
		{70, "不健康"},
		{90, "非常不健康"},
		{120, "危险"},
	}
	for _, tt := range tests {
		data := &AQResponse{Current: AQCurrent{EuropeanAQI: tt.aqi}}
		result := formatAirQuality(data, "Test")
		if !contains(result, tt.label) {
			t.Errorf("AQI %.0f should show %q, got: %s", tt.aqi, tt.label, result)
		}
	}
}

func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
