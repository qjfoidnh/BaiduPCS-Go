package baidupcs

import (
	"fmt"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil"
	"github.com/qjfoidnh/BaiduPCS-Go/requester"
	"github.com/tidwall/gjson"
	"io/ioutil"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type (
	// ShareOption 分享可选项
	TransferOption struct {
		Download bool // 是否直接开始下载
		Collect  bool // 多文件整合
		Rname    bool // 随机改文件名
		FsID     string // 指定fs_id转存
	}
)

func (pcs *BaiduPCS) GenerateShareQueryURL(subPath string, params map[string]string) *url.URL {
	shareURL := &url.URL{
		Scheme: GetHTTPScheme(true),
		Host:   PanBaiduCom,
		Path:   "/share/" + subPath,
	}
	uv := shareURL.Query()
	for key, value := range params {
		uv.Set(key, value)
	}

	shareURL.RawQuery = uv.Encode()
	return shareURL
}

func (pcs *BaiduPCS) ExtractShareInfo(shareURL, shardID, shareUK, bdstoken string) (res map[string]string) {
	res = make(map[string]string)
	dataReadCloser, panError := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodGet, shareURL, nil, map[string]string{
		"User-Agent":   requester.UserAgent,
		"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
	})
	if panError != nil {
		res["ErrMsg"] = "提交分享项查询请求时发生错误"
		return
	}
	defer dataReadCloser.Close()
	body, _ := ioutil.ReadAll(dataReadCloser)
	errno := gjson.Get(string(body), `errno`).Int()
	if errno != 0 {
		res["ErrMsg"] = fmt.Sprintf("未知错误, 错误码%d", errno)
		if errno == 8001 {
			res["ErrMsg"] = "已触发验证, 请稍后再试"
		}
		return
	}
	res["filename"] = gjson.Get(string(body), `list.0.server_filename`).String()
	fsidList := gjson.Get(string(body), `list.#.fs_id`).Array()
	var fidsStr string = "["
	for _, sid := range fsidList {
		fidsStr += sid.String() + ","
	}

	res["shareid"] = shardID
	res["from"] = shareUK
	res["bdstoken"] = bdstoken
	shareUrl := &url.URL{
		Scheme: GetHTTPScheme(true),
		Host:   PanBaiduCom,
		Path:   "/share/transfer",
	}
	uv := shareUrl.Query()
	uv.Set("app_id", PanAppID)
	uv.Set("channel", "chunlei")
	uv.Set("clienttype", "0")
	uv.Set("web", "1")
	for key, value := range res {
		uv.Set(key, value)
	}
	res["item_num"] = strconv.Itoa(len(fsidList))
	res["ErrMsg"] = "success"
	res["fs_id"] = fidsStr[:len(fidsStr)-1] + "]"
	shareUrl.RawQuery = uv.Encode()
	res["shareUrl"] = shareUrl.String()
	return
}

func (pcs *BaiduPCS) PostShareQuery(url string, referer string, data map[string]string) (res map[string]string) {
	dataReadCloser, panError := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodPost, url, data, map[string]string{
		"User-Agent":   requester.UserAgent,
		"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
		"Referer":      referer,
	})
	res = make(map[string]string)
	if panError != nil {
		res["ErrMsg"] = "提交分享项查询请求时发生错误"
		return
	}
	defer dataReadCloser.Close()
	body, _ := ioutil.ReadAll(dataReadCloser)
	errno := gjson.Get(string(body), `errno`).Int()
	if errno != 0 {
		res["ErrMsg"] = fmt.Sprintf("未知错误, 错误码%d", errno)
		if errno == -9 {
			res["ErrMsg"] = "提取码错误"
		}
		return
	}
	res["randsk"] = gjson.Get(string(body), `randsk`).String()
	res["ErrMsg"] = "0"
	return
}

func (pcs *BaiduPCS) AccessSharePage(featurestr string, first bool) (tokens map[string]string) {
	tokens = make(map[string]string)
	tokens["ErrMsg"] = "0"
	headers := make(map[string]string)
	headers["User-Agent"] = NetdiskUA // 修 #534：Chrome 76 UA 被百度反爬弹到无 loginstate 的登录页；netdisk 客户端 UA 放行拿真实分享页
	headers["Referer"] = "https://pan.baidu.com/disk/home"
	if !first {
		headers["Referer"] = fmt.Sprintf("https://pan.baidu.com/share/init?surl=%s", featurestr[1:])
	}
	shareLink := fmt.Sprintf("https://pan.baidu.com/s/%s", featurestr)

	dataReadCloser, panError := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodGet, shareLink, nil, headers)

	if panError != nil {
		tokens["ErrMsg"] = "访问分享页失败"
		return
	}
	defer dataReadCloser.Close()
	body, _ := ioutil.ReadAll(dataReadCloser)
	notFoundFlag := strings.Contains(string(body), "platform-non-found")
	errorPageTitle := strings.Contains(string(body), "error-404")
	if errorPageTitle {
		tokens["ErrMsg"] = "页面不存在"
		return
	}
	if notFoundFlag {
		tokens["ErrMsg"] = "分享链接已失效"
		return
	} else {
		re, _ := regexp.Compile(`(\{.+?loginstate.+?\})`) // 修 #534：旧页 locals.mset({...}); 要求 )，新页 try{{...}}; 无 )，去 \)\; 终结符兼容两者
		sub := re.FindSubmatch(body)
		if len(sub) < 2 {
			tokens["ErrMsg"] = "请确认登录参数中已经包含了网盘STOKEN"
			return
		}
		tokens["bdstoken"] = gjson.Get(string(sub[1]), `bdstoken`).String()
		tokens["uk"] = gjson.Get(string(sub[1]), `uk`).String()
		tokens["share_uk"] = gjson.Get(string(sub[1]), `share_uk`).String()
		tokens["shareid"] = gjson.Get(string(sub[1]), `shareid`).String()
		return
	}

}

func (pcs *BaiduPCS) GenerateRequestQuery(mode string, params map[string]string) (res map[string]string) {
	res = make(map[string]string)
	res["ErrNo"] = "0"
	headers := map[string]string{
		"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/76.0.3809.100 Safari/537.36",
		"Referer":    params["referer"],
	}
	if mode == "POST" {
		headers["Content-Type"] = "application/x-www-form-urlencoded"
	}
	postdata := make(map[string]string)
	postdata["fsidlist"] = params["fs_id"]
	postdata["path"] = params["path"]
	dataReadCloser, panError := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, mode, params["shareUrl"], postdata, headers)
	if panError != nil {
		res["ErrNo"] = "1"
		res["ErrMsg"] = "网络错误"
		return
	}
	defer dataReadCloser.Close()
	body, err := ioutil.ReadAll(dataReadCloser)
	if err != nil {
		res["ErrNo"] = "-1"
		res["ErrMsg"] = "未知错误"
		return
	}
	if !gjson.Valid(string(body)) {
		res["ErrNo"] = "2"
		res["ErrMsg"] = "返回json解析错误"
		return
	}
	errno := gjson.Get(string(body), `errno`).Int()
	if errno != 0 {
		res["ErrNo"] = "3"
		res["ErrMsg"] = "获取分享项元数据错误"
		if mode == "POST" && errno == 12 {
			path := gjson.Get(string(body), `info.0.path`).String()
			_, file := filepath.Split(path) // Should be path.Split here, but never mind~
			_errno := gjson.Get(string(body), `info.0.errno`).Int()
			targetFileNums := gjson.Get(string(body), `target_file_nums`).Int()
			targetFileNumsLimit := gjson.Get(string(body), `target_file_nums_limit`).Int()
			if targetFileNums > targetFileNumsLimit {
				res["ErrNo"] = "4"
				res["ErrMsg"] = fmt.Sprintf("转存文件数%d超过当前用户上限, 当前用户单次最大转存数%d", targetFileNums, targetFileNumsLimit)
				res["limit"] = fmt.Sprintf("%d", targetFileNumsLimit)
			} else if _errno == -30 {
				res["ErrNo"] = "9"
				res["ErrMsg"] = fmt.Sprintf("当前目录下已有%s同名文件/文件夹", file)
			} else {
				res["ErrMsg"] = fmt.Sprintf("未知错误, 错误代码%d", _errno)
			}
		} else if mode == "POST" && errno == 4 {
			res["ErrMsg"] = fmt.Sprintf("文件重复")
		}
		return
	}

	_, res["filename"] = filepath.Split(gjson.Get(string(body), `info.0.path`).String())
	filenames := gjson.Get(string(body), `info.#.path`).Array()
	filenamesStr := ""
	for _, _path := range filenames {
		filenamesStr += "," + path.Base(_path.String())
	}
	if len(filenamesStr) < 1 {
		res["filenames"] = "default" + pcsutil.GenerateRandomString(5)
	} else {
		res["filenames"] = filenamesStr[1:]
	}
	if len(gjson.Get(string(body), `info.#.fsid`).Array()) > 1 {
		res["filename"] += "等多个文件/文件夹"
	}
	return
}

// ApaasTransfer 转存百度网盘企业版 (/apaas/share) 分享链接到指定网盘目录
func (pcs *BaiduPCS) ApaasTransfer(surl, pwd, destPath string, opt *TransferOption) (res map[string]string) {
	res = make(map[string]string)
	res["ErrNo"] = "0"

	sharePageURL := fmt.Sprintf("%s://%s/apaas/share?surl=%s", GetHTTPScheme(true), PanBaiduCom, url.QueryEscape(surl))
	baseHeaders := map[string]string{
		"User-Agent":       requester.UserAgent,
		"Referer":          sharePageURL,
		"X-Requested-With": "XMLHttpRequest",
	}

	// 1. 校验提取码，服务端会通过 Set-Cookie 下发 PAN_APAAS_SHARE_SPWD
	if pwd != "" {
		verifyURL := (&url.URL{
			Scheme:   GetHTTPScheme(true),
			Host:     PanBaiduCom,
			Path:     "/apaas/api/share/getspwd",
			RawQuery: url.Values{"short_url": {surl}, "product": {""}}.Encode(),
		}).String()
		verifyHeaders := map[string]string{
			"User-Agent":       requester.UserAgent,
			"Referer":          sharePageURL,
			"Content-Type":     "application/x-www-form-urlencoded",
			"X-Requested-With": "XMLHttpRequest",
		}
		rc, panErr := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodPost, verifyURL, map[string]string{"pwd": pwd}, verifyHeaders)
		if panErr != nil {
			res["ErrNo"] = "1"
			res["ErrMsg"] = "校验提取码请求失败"
			return
		}
		body, _ := ioutil.ReadAll(rc)
		rc.Close()
		if gjson.GetBytes(body, "errno").Int() != 0 || gjson.GetBytes(body, "data.errno").Int() != 0 {
			msg := gjson.GetBytes(body, "data.show_msg").String()
			if msg == "" {
				msg = gjson.GetBytes(body, "show_msg").String()
			}
			if msg == "" {
				msg = "提取码错误或分享链接无效"
			}
			res["ErrNo"] = "2"
			res["ErrMsg"] = msg
			return
		}
	}

	// 2. 访问分享页，解析 window.yunData
	pageRC, panErr := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodGet, sharePageURL, nil, map[string]string{
		"User-Agent": requester.UserAgent,
		"Referer":    sharePageURL,
	})
	if panErr != nil {
		res["ErrNo"] = "1"
		res["ErrMsg"] = "访问企业分享页失败"
		return
	}
	pageBody, _ := ioutil.ReadAll(pageRC)
	pageRC.Close()

	re := regexp.MustCompile(`window\.yunData\s*=\s*(\{.*?\});`)
	sub := re.FindSubmatch(pageBody)
	if len(sub) < 2 {
		res["ErrNo"] = "2"
		res["ErrMsg"] = "未解析到分享数据，链接可能已失效"
		return
	}
	yd := sub[1]
	if gjson.GetBytes(yd, "user.loginstate").Int() != 1 {
		res["ErrNo"] = "2"
		res["ErrMsg"] = "请确认登录参数中已经包含了完整网盘 Cookie"
		return
	}

	bdstoken := gjson.GetBytes(yd, "user.bdstoken").String()
	spwd := gjson.GetBytes(yd, "spwd").String()
	shortURL := gjson.GetBytes(yd, "shareInfo.link_info.short_url").String()
	if shortURL == "" {
		shortURL = surl
	}

	// 3. 收集根目录所有分享项，超过 100 项时翻页拉全
	totalCount := int(gjson.GetBytes(yd, "shareList.count").Int())
	fsids := make([]string, 0)
	names := make([]string, 0)
	for _, item := range gjson.GetBytes(yd, "shareList.list").Array() {
		fsids = append(fsids, item.Get("fsid").String())
		names = append(names, item.Get("server_filename").String())
	}

	commonQuery := func(extra map[string]string) string {
		uv := url.Values{
			"clienttype": {"0"},
			"app_id":     {PanAppID},
			"web":        {"1"},
			"channel":    {"chunlei"},
			"bdstoken":   {bdstoken},
		}
		for k, v := range extra {
			uv.Set(k, v)
		}
		return uv.Encode()
	}

	for page := 2; len(fsids) < totalCount; page++ {
		listURL := (&url.URL{
			Scheme:   GetHTTPScheme(true),
			Host:     PanBaiduCom,
			Path:     "/apaas/1.0/share/list",
			RawQuery: commonQuery(map[string]string{"short_url": shortURL, "product": ""}),
		}).String()
		listPost := map[string]string{
			"spwd":       spwd,
			"dir":        "/",
			"page_size":  "100",
			"page":       strconv.Itoa(page),
			"order_by":   "name",
			"desc_order": "1",
		}
		baseHeaders["Content-Type"] = "application/x-www-form-urlencoded"
		lrc, lErr := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodPost, listURL, listPost, baseHeaders)
		if lErr != nil {
			break
		}
		lBody, _ := ioutil.ReadAll(lrc)
		lrc.Close()
		batch := gjson.GetBytes(lBody, "data.list").Array()
		if len(batch) == 0 {
			break
		}
		for _, item := range batch {
			fsids = append(fsids, item.Get("fsid").String())
			names = append(names, item.Get("server_filename").String())
		}
	}

	if opt != nil && opt.FsID != "" {
		fsids = []string{opt.FsID}
		names = []string{"user_specified_file"}
	}
	if len(fsids) == 0 {
		res["ErrNo"] = "3"
		res["ErrMsg"] = "分享链接中没有可转存的文件"
		return
	}

	if destPath != "/" {
		destPath = strings.TrimRight(destPath, "/")
	}
	displayName := names[0]
	if len(names) > 1 && opt != nil && opt.Collect {
		displayName += "等文件"
		destPath = path.Join(destPath, displayName)
		pcs.Mkdir(destPath)
	}

	quoted := make([]string, len(fsids))
	for i, id := range fsids {
		quoted[i] = `"` + id + `"`
	}
	fsidJSON := "[" + strings.Join(quoted, ",") + "]"

	// 4. 提交异步转存任务
	transferURL := (&url.URL{
		Scheme:   GetHTTPScheme(true),
		Host:     PanBaiduCom,
		Path:     "/apaas/1.0/share/transfer",
		RawQuery: commonQuery(nil),
	}).String()
	transferPost := map[string]string{
		"fsid_list": fsidJSON,
		"to_path":   destPath,
		"spwd":      spwd,
		"short_url": shortURL,
		"async":     "1",
		"ondup":     "newcopy",
		"product":   "",
	}
	baseHeaders["Content-Type"] = "application/x-www-form-urlencoded"
	trc, tErr := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodPost, transferURL, transferPost, baseHeaders)
	if tErr != nil {
		res["ErrNo"] = "1"
		res["ErrMsg"] = "提交企业转存请求失败"
		return
	}
	tBody, _ := ioutil.ReadAll(trc)
	trc.Close()

	if gjson.GetBytes(tBody, "errno").Int() != 0 || gjson.GetBytes(tBody, "data.errno").Int() != 0 {
		msg := gjson.GetBytes(tBody, "data.show_msg").String()
		if msg == "" {
			msg = gjson.GetBytes(tBody, "show_msg").String()
		}
		if msg == "" {
			msg = fmt.Sprintf("转存失败, errno=%d", gjson.GetBytes(tBody, "errno").Int())
		}
		res["ErrNo"] = "3"
		res["ErrMsg"] = msg
		return
	}

	taskID := gjson.GetBytes(tBody, "data.task_id").String()
	if taskID != "" {
		queryURL := (&url.URL{
			Scheme:   GetHTTPScheme(true),
			Host:     PanBaiduCom,
			Path:     "/apaas/1.0/share/taskquery",
			RawQuery: commonQuery(nil),
		}).String()
		queryPost := map[string]string{
			"task_id":   taskID,
			"short_url": shortURL,
			"spwd":      spwd,
		}
		for i := 0; i < 30; i++ {
			time.Sleep(1500 * time.Millisecond)
			qrc, qErr := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodPost, queryURL, queryPost, baseHeaders)
			if qErr != nil {
				continue
			}
			qBody, _ := ioutil.ReadAll(qrc)
			qrc.Close()
			status := gjson.GetBytes(qBody, "data.status").String()
			if status == "success" {
				break
			}
			if status == "failed" {
				res["ErrNo"] = "3"
				res["ErrMsg"] = fmt.Sprintf("转存任务失败: %s", string(qBody))
				return
			}
		}
	}

	res["filename"] = displayName
	if len(names) > 1 && (opt == nil || !opt.Collect) {
		res["filename"] += "等多个文件/文件夹"
	}
	res["filenames"] = strings.Join(names, ",")
	return
}

func (pcs *BaiduPCS) SuperTransfer(params map[string]string, limit string) {
	//headers := map[string]string{
	//	"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/76.0.3809.100 Safari/537.36",
	//	"Referer":    params["referer"],
	//}
	//limit_num, _ := strconv.Atoi(limit)
	//fsidlist_str := params["fs_id"]
	//fsidlist := strings.Split(fsidlist_str[1:len(fsidlist_str)-1], ",")
	//listUrl := &url.URL{
	//	Scheme: GetHTTPScheme(true),
	//	Host:   PanBaiduCom,
	//	Path:   "/share/list",
	//}
	//uv := listUrl.Query()
	//uv.Set("app_id", PanAppID)
	//uv.Set("channel", "chunlei")
	//uv.Set("clienttype", "0")
	//uv.Set("web", "1")
	//uv.Set("page", "1")
	//uv.Set("num", "100")
	//uv.Set("shorturl", params["shorturl"])
	//uv.Set("root", "1")
	//dataReadCloser, panError := pcs.sendReqReturnReadCloser(reqTypePan, OperationShareFileSavetoLocal, http.MethodGet, listUrl.String(), nil, headers)
	//if panError != nil {
	//	res["ErrNo"] = "1"
	//	res["ErrMsg"] = "网络错误"
	//	return
	//}
	//defer dataReadCloser.Close()
	//body, err := ioutil.ReadAll(dataReadCloser)
	//res["ErrNo"] = "-1"
	//if err != nil {
	//	res["ErrMsg"] = "未知错误"
	//	return
	//}
	return

}
