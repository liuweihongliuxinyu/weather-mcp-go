/*
Weather MCP Server — Go 实现

对比 Python 版本的关键差异（边学边记）：
 1. 类型安全：Go struct + jsonschema tag vs Python 手写 dict schema
 2. Tool 注册：mcp.AddTool() 泛型函数 vs @server.call_tool() 装饰器
 3. HTTP 客户端：net/http（标准库）vs httpx（第三方）
 4. 错误处理：显式 error 返回 vs try/except
 5. 并发模型：goroutine vs async/await
 6. 部署：单二进制文件 vs pip install + 依赖
*/

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ── 常量 ─────────────────────────────────────────────

const (
	wttrBase      = "https://wttr.in"
	geocodingAPI  = "https://geocoding-api.open-meteo.com/v1/search"
	airQualityAPI = "https://air-quality-api.open-meteo.com/v1/air-quality"
	userAgent     = "WeatherMCP-Go/0.1.0"
)

var httpClient = &http.Client{Timeout: 10 * time.Second}

// ── 共享类型 ──────────────────────────────────────────

// WeatherOutput 是所有工具的共用输出。
// 「对比 Python」: Go SDK 要求输出类型必须是 struct（JSON Schema object），
// 不能是裸 string/int。这强迫你设计结构化的输出格式。
// Python 没有这个限制，但也没有编译期保证。
type WeatherOutput struct {
	Result string `json:"result" jsonschema:"天气查询结果文本"`
}

// CityInput 是所有工具共用的输入 — 只需要一个城市名。
// 「对比 Python」: Go 用 struct tag 定义 schema，编译期检查类型；
// Python 用 dict 手写 JSON Schema，运行时才报错。
type CityInput struct {
	City string `json:"city" jsonschema:"城市名称，支持中文和英文。例如：北京、Shanghai、Tokyo"`
}

type ForecastInput struct {
	City string `json:"city" jsonschema:"城市名称，支持中文和英文"`
	Days int    `json:"days,omitempty" jsonschema:"预报天数（1-3），默认3"`
}

// ── wttr.in JSON 响应结构 ─────────────────────────────

type WeatherDesc struct {
	Value string `json:"value"`
}

type CurrentCondition struct {
	TempC       string       `json:"temp_C"`
	FeelsLikeC  string       `json:"FeelsLikeC"`
	WeatherDesc []WeatherDesc `json:"weatherDesc"`
	Windspeed   string       `json:"windspeedKmph"`
	Winddir     string       `json:"winddir16Point"`
	Humidity    string       `json:"humidity"`
	Visibility  string       `json:"visibility"`
	UVIndex     string       `json:"uvIndex"`
	Pressure    string       `json:"pressure"`
}

type Hourly struct {
	WeatherDesc []WeatherDesc `json:"weatherDesc"`
}

type WeatherDay struct {
	Date     string  `json:"date"`
	MaxTempC string  `json:"maxtempC"`
	MinTempC string  `json:"mintempC"`
	Hourly   []Hourly `json:"hourly"`
}

type WttrResponse struct {
	CurrentCondition []CurrentCondition `json:"current_condition"`
	Weather          []WeatherDay       `json:"weather"`
}

// ── Open-Meteo 响应结构 ──────────────────────────────

type GeoResult struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type GeoResponse struct {
	Results []GeoResult `json:"results"`
}

type AQCurrent struct {
	EuropeanAQI     float64 `json:"european_aqi"`
	PM25            float64 `json:"pm2_5"`
	PM10            float64 `json:"pm10"`
	NitrogenDioxide float64 `json:"nitrogen_dioxide"`
	SulphurDioxide  float64 `json:"sulphur_dioxide"`
	Ozone           float64 `json:"ozone"`
}

type AQResponse struct {
	Current AQCurrent `json:"current"`
}

// ── 业务逻辑层（纯 HTTP，不知道 MCP 的存在）─────────────

func fetchWeatherJSON(city string) (*WttrResponse, error) {
	u := fmt.Sprintf("%s/%s?format=j1", wttrBase, url.PathEscape(city))
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}

	var data WttrResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}
	return &data, nil
}

func geocodeCity(city string) (*GeoResult, error) {
	u := fmt.Sprintf("%s?name=%s&count=1&language=zh", geocodingAPI, url.QueryEscape(city))
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var data GeoResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	if len(data.Results) == 0 {
		return nil, fmt.Errorf("城市未找到: %s", city)
	}
	return &data.Results[0], nil
}

func fetchAirQuality(lat, lon float64) (*AQResponse, error) {
	u := fmt.Sprintf("%s?latitude=%.4f&longitude=%.4f&current=european_aqi,pm2_5,pm10,nitrogen_dioxide,sulphur_dioxide,ozone",
		airQualityAPI, lat, lon)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var data AQResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	return &data, nil
}

// ── 格式化函数 ────────────────────────────────────────

func formatCurrentWeather(data *WttrResponse, city string) string {
	if len(data.CurrentCondition) == 0 {
		return fmt.Sprintf("无法解析 %s 的天气数据", city)
	}
	c := data.CurrentCondition[0]
	return fmt.Sprintf(
		"📍 %s 当前天气\n━━━━━━━━━━━━━━━━━━━━━━━\n"+
			"🌡  温度:     %s°C（体感 %s°C）\n"+
			"☁️  天气:     %s\n"+
			"💨 风速:     %s km/h %s\n"+
			"💧 湿度:     %s%%\n"+
			"👁  能见度:   %s km\n"+
			"🔆 紫外线:   %s\n"+
			"🔵 气压:     %s hPa",
		city, c.TempC, c.FeelsLikeC,
		c.WeatherDesc[0].Value,
		c.Windspeed, c.Winddir,
		c.Humidity, c.Visibility,
		c.UVIndex, c.Pressure,
	)
}

func formatForecast(data *WttrResponse, city string, days int) string {
	if len(data.Weather) == 0 {
		return fmt.Sprintf("无法解析 %s 的预报数据", city)
	}
	if days > len(data.Weather) {
		days = len(data.Weather)
	}
	if days > 3 {
		days = 3
	}

	out := fmt.Sprintf("📍 %s 未来 %d 天预报\n━━━━━━━━━━━━━━━━━━━━━━━\n", city, days)
	for i := 0; i < days; i++ {
		d := data.Weather[i]
		desc := "未知"
		if len(d.Hourly) > 4 && len(d.Hourly[4].WeatherDesc) > 0 {
			desc = d.Hourly[4].WeatherDesc[0].Value
		}
		out += fmt.Sprintf("📅 %s  %s°C ~ %s°C  %s\n", d.Date, d.MinTempC, d.MaxTempC, desc)
	}
	return out
}

func formatAirQuality(data *AQResponse, city string) string {
	c := data.Current
	aqi := c.EuropeanAQI

	var level string
	switch {
	case aqi <= 20:
		level = "🟢 好"
	case aqi <= 40:
		level = "🟡 中等"
	case aqi <= 60:
		level = "🟠 对敏感人群不健康"
	case aqi <= 80:
		level = "🔴 不健康"
	case aqi <= 100:
		level = "🟣 非常不健康"
	default:
		level = "⛔ 危险"
	}

	return fmt.Sprintf(
		"📍 %s 空气质量\n━━━━━━━━━━━━━━━━━━━━━━━\n"+
			"📊 AQI (欧洲):  %.0f — %s\n"+
			"🫁 PM2.5:       %.1f μg/m³\n"+
			"🧱 PM10:        %.1f μg/m³\n"+
			"💨 NO₂:         %.1f μg/m³\n"+
			"🏭 SO₂:         %.1f μg/m³\n"+
			"☀️  O₃:          %.1f μg/m³",
		city, aqi, level,
		c.PM25, c.PM10,
		c.NitrogenDioxide, c.SulphurDioxide, c.Ozone,
	)
}

// ── MCP Tool 处理器 ───────────────────────────────────

// 「对比 Python」: Go 用泛型 mcp.AddTool[Input, Output]()，
// 输入/输出类型通过 struct tag 自动生成 JSON Schema。
// Python 需要手写 input_schema dict。

func handleCurrentWeather(ctx context.Context, req *mcp.CallToolRequest, input CityInput) (
	*mcp.CallToolResult,
	WeatherOutput,
	error,
) {
	if input.City == "" {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "❌ 请提供城市名称"}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	data, err := fetchWeatherJSON(input.City)
	if err != nil {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("❌ %v", err)}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	text := formatCurrentWeather(data, input.City)
	return nil, WeatherOutput{Result: text}, nil // ← StructuredContent 放 output 参数
}

func handleForecast(ctx context.Context, req *mcp.CallToolRequest, input ForecastInput) (
	*mcp.CallToolResult, WeatherOutput, error,
) {
	if input.City == "" {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "❌ 请提供城市名称"}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	if input.Days <= 0 || input.Days > 3 {
		input.Days = 3
	}
	data, err := fetchWeatherJSON(input.City)
	if err != nil {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("❌ %v", err)}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	text := formatForecast(data, input.City, input.Days)
	return nil, WeatherOutput{Result: text}, nil
}

func handleAirQuality(ctx context.Context, req *mcp.CallToolRequest, input CityInput) (
	*mcp.CallToolResult, WeatherOutput, error,
) {
	if input.City == "" {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "❌ 请提供城市名称"}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	geo, err := geocodeCity(input.City)
	if err != nil {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("❌ %v", err)}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	data, err := fetchAirQuality(geo.Latitude, geo.Longitude)
	if err != nil {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("❌ %v", err)}},
			IsError: true,
		}, WeatherOutput{}, nil
	}
	text := formatAirQuality(data, input.City)
	return nil, WeatherOutput{Result: text}, nil
}

// ── Resource 原语 ──────────────────────────────────────

// 「对比 Python vs Go」:
// Python: @server.list_resources() 装饰器 + @server.read_resource() 装饰器
// Go:     server.AddResource(r, handler) 方法调用
// Go 把 Resource 定义和 handler 绑定在一起，更内聚。

var supportedCities = []string{
	"北京", "上海", "广州", "深圳", "成都", "杭州", "武汉",
	"Tokyo", "London", "New York", "Paris", "Berlin", "Sydney",
}

func handleReadCities(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	jsonBytes, _ := json.MarshalIndent(supportedCities, "", "  ")
	text := string(jsonBytes)
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{
			{URI: req.Params.URI, MIMEType: "application/json", Text: text},
		},
	}, nil
}

// ── Prompt 原语 ────────────────────────────────────────

func handleWeatherReport(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	city := req.Params.Arguments["city"]
	if city == "" {
		city = "北京"
	}
	style := req.Params.Arguments["style"]
	if style == "" {
		style = "brief"
	}

	prompts := map[string]string{
		"brief":    fmt.Sprintf("请查询 %s 的当前天气，用 2-3 句话简要描述。", city),
		"detailed": fmt.Sprintf("请查询 %s 的当前天气和未来 3 天预报，给出详细的天气分析，包括温度变化趋势、降水概率、风速等。", city),
		"travel":   fmt.Sprintf("请查询 %s 的当前天气、预报和空气质量，并基于天气情况给出出行建议（是否需要带伞、穿衣建议、是否适合户外活动）。", city),
	}

	return &mcp.GetPromptResult{
		Description: fmt.Sprintf("%s 天气报告 (%s)", city, style),
		Messages: []*mcp.PromptMessage{
			{
				Role:    "user",
				Content: &mcp.TextContent{Text: prompts[style]},
			},
		},
	}, nil
}

// ── main ──────────────────────────────────────────────

func main() {
	// 「对比 Python」:
	// Python: Server(name="weather", version="0.1.0")
	// Go:     mcp.NewServer(&mcp.Implementation{...}, nil)
	//
	// Go 用 struct 传参，强类型 + 编译期检查；
	// Python 用 kwargs，运行时才知道缺了参数。

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "weather",
		Version: "0.1.0",
	}, nil)

	// 「对比 Python」:
	// Python: @server.call_tool() 装饰器 + 手写 input_schema
	// Go:     mcp.AddTool(server, &mcp.Tool{...}, handler)
	//         输入 schema 从 struct tag 自动生成！

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_current_weather",
		Description: "查询一个城市的实时天气，包括温度、体感温度、天气描述、风速、湿度、能见度、紫外线指数、气压。支持中文城市名（如 '北京'）和英文城市名（如 'Tokyo'）。不需要 API Key。",
	}, handleCurrentWeather)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_forecast",
		Description: "查询一个城市未来几天的天气预报，包括每日最高/最低温度和天气描述。支持中文和英文城市名。",
	}, handleForecast)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_air_quality",
		Description: "查询一个城市的空气质量指数（AQI），包括 PM2.5、PM10、NO₂、SO₂、O₃ 等污染物浓度。支持中文和英文城市名。不需要 API Key。",
	}, handleAirQuality)

	// Resource: 暴露数据给 AI 读取
	server.AddResource(&mcp.Resource{
		URI:         "weather://cities",
		Name:        "支持的城市",
		Description: "Weather MCP Server 支持查询天气的城市列表",
		MIMEType:    "application/json",
	}, handleReadCities)

	// Prompt: 预置提示词模板
	server.AddPrompt(&mcp.Prompt{
		Name:        "weather-report",
		Description: "生成指定城市的天气报告摘要",
		Arguments: []*mcp.PromptArgument{
			{Name: "city", Description: "城市名称", Required: true},
			{Name: "style", Description: "报告风格：brief/detailed/travel", Required: false},
		},
	}, handleWeatherReport)

	// 「对比 Python」:
	// Python: anyio.run(run_server) → async with stdio_server()
	// Go:     server.Run(ctx, &mcp.StdioTransport{})
	//         Go 的 context 比 asyncio 更直观，没有彩色函数问题

	log.SetOutput(os.Stderr)
	log.SetPrefix("[WeatherMCP-Go] ")

	log.Println("🌤  Weather MCP Server (Go) starting on stdio...")
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
