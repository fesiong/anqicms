package controller

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
)

const PlaceApi = "https://places.anqicms.com/v1"

// ApiPlaceCountries 获取国家列表，供前台地址级联与后台运费设置使用。
func ApiPlaceCountries(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	resp, err := library.GetURLData(PlaceApi+"/countries", currentSite.System.BaseUrl, 10)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	var countries []interface{}
	_ = json.Unmarshal([]byte(resp.Body), &countries)

	// 仅前台路径按可售国家白名单过滤；后台运费设置页必须拿到全量列表，否则白名单保存后无法再添加新国家（自锁）。
	isFront := ctx.Path() == "/api/place/countries" || ctx.URLParam("sale_filter") == "1"
	if isFront && currentSite.Shipping != nil && len(currentSite.Shipping.SaleCountries) > 0 {
		filtered, err := filterCountriesBySaleWhitelist([]byte(resp.Body), currentSite.Shipping.SaleCountries)
		if err != nil {
			log.Printf("filter countries by sale whitelist failed: %v", err)
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		var parsed []interface{}
		if err = json.Unmarshal(filtered, &parsed); err != nil {
			log.Printf("filter countries result decode failed: %v", err)
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		countries = parsed
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": countries,
	})
}

// filterCountriesBySaleWhitelist 按可售国家/地区白名单过滤 /countries 的原始 JSON 响应。
// 白名单为空返回原始响应；解析失败返回错误（调用方必须 fail closed，不得静默返回全量）。
// 上游字段：iso2（ISO2 代码）、name（国家名称）。
func filterCountriesBySaleWhitelist(raw []byte, allowed []config.PlaceItem) ([]byte, error) {
	if len(allowed) == 0 {
		return raw, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	allowedCodes := make(map[string]struct{}, len(allowed))
	allowedNames := make(map[string]struct{}, len(allowed))
	for _, item := range allowed {
		if code := strings.ToUpper(strings.TrimSpace(item.CountryCode)); code != "" {
			allowedCodes[code] = struct{}{}
		}
		if name := strings.ToLower(strings.TrimSpace(item.Country)); name != "" {
			allowedNames[name] = struct{}{}
		}
	}
	kept := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var meta struct {
			Iso2 string `json:"iso2"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(item, &meta); err != nil {
			return nil, err
		}
		code := strings.ToUpper(strings.TrimSpace(meta.Iso2))
		name := strings.ToLower(strings.TrimSpace(meta.Name))
		matched := false
		if code != "" {
			_, matched = allowedCodes[code]
		}
		if !matched && name != "" {
			_, matched = allowedNames[name]
		}
		if matched {
			kept = append(kept, item)
		}
	}
	return json.Marshal(kept)
}

// ApiPlaceCountryStates 按国家获取州/省列表。
//
// 参数说明：
//   - 查询参数 "country_code": 国家 ISO2 代码，例如 CN。
//   - 查询参数 "country_name": 国家名称；与 country_code 至少传一个。
func ApiPlaceCountryStates(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	countryCode := ctx.URLParam("country_code")
	countryName := ctx.URLParam("country_name")
	if countryCode == "" && countryName == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "Country Code or Name is required",
		})
		return
	}
	var resp *library.RequestData
	var err error
	if countryName != "" {
		resp, err = library.GetURLData(PlaceApi+"/countries/states?country_name="+countryName, currentSite.System.BaseUrl, 10)
	} else {
		resp, err = library.GetURLData(PlaceApi+"/countries/"+countryCode+"/states", currentSite.System.BaseUrl, 10)
	}
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	var states []interface{}
	_ = json.Unmarshal([]byte(resp.Body), &states)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": states,
	})
}

// ApiPlaceCountryCities 按国家/州获取城市列表。
//
// 参数说明：
//   - 查询参数 "country_code": 国家 ISO2 代码，例如 CN。
//   - 查询参数 "state_code": 州/省代码，可选。
//   - 查询参数 "country_name": 国家名称；与 country_code 至少传一个。
//   - 查询参数 "state_name": 州/省名称，可选。
func ApiPlaceCountryCities(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	countryCode := ctx.URLParam("country_code")
	stateCode := ctx.URLParam("state_code")
	countryName := ctx.URLParam("country_name")
	stateName := ctx.URLParam("state_name")
	if countryCode == "" && countryName == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "Country Code or Name is required",
		})
		return
	}
	var err error
	var resp *library.RequestData
	if countryName != "" {
		resp, err = library.GetURLData(PlaceApi+"/countries/cities?country_name="+countryName+"&state_name="+stateName, currentSite.System.BaseUrl, 10)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else {
		if stateCode == "" {
			resp, err = library.GetURLData(PlaceApi+"/countries/"+countryCode+"/cities", currentSite.System.BaseUrl, 10)
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  err.Error(),
				})
				return
			}
		} else {
			resp, err = library.GetURLData(PlaceApi+"/countries/"+countryCode+"/states/"+stateCode+"/cities", currentSite.System.BaseUrl, 10)
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  err.Error(),
				})
				return
			}
		}
	}

	var cities []interface{}
	_ = json.Unmarshal([]byte(resp.Body), &cities)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": cities,
	})
}

func ApiPlaceAutocomplete(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req map[string]interface{}
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	authSetting := currentSite.GetGoogleAuthSetting()
	if authSetting.PlacesApiKey == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.Tr("GooglePlacesApiKeyNotSet"),
		})
	}

	if req["regionCode"] != nil && req["includedRegionCodes"] == nil {
		regionCode, _ := req["regionCode"].(string)
		req["includedRegionCodes"] = []string{regionCode}
	}

	resp, err := library.Request("https://places.googleapis.com/v1/places:autocomplete", &library.Options{
		Timeout: 10,
		Method:  "POST",
		Type:    "json",
		Data:    req,
		Header:  map[string]string{"X-Goog-Api-Key": authSetting.PlacesApiKey},
	})
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	var respData map[string]interface{}
	_ = json.Unmarshal([]byte(resp.Body), &respData)
	if respData["error"] != nil {
		message, _ := respData["error"].(map[string]interface{})["message"]
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  message,
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": respData,
	})
}
