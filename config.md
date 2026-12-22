# 設定檔

直接執行時，程式會讀取工作目錄的 `config.yaml`。使用 Docker Compose 時，請編輯主機上的 `data/config.yaml`。表格中的 `.` 表示下一層，`[]` 表示清單。

透過 Telegram 修改設定時直接寫回 `config.yaml`，SQLite 不另存設定。每個實例支援多位管理者，同時最多綁定一個推播聊天室。

## Editor completion

The [JSON Schema](config.schema.json) provides YAML completion and diagnostics. In VS Code, open the repository as a folder with the Red Hat YAML extension. For a standalone configuration, place the schema beside your YAML and add this comment at the top.

```yaml
# yaml-language-server: $schema=./config.schema.json
```

Select a region before an area, or an MRT line before a station, to narrow the suggestions. Run `peekabell check` to verify filter and preference references, combined ranges, time zones, and schedules. Update the local schema when replacing the binary.

## 應用程式

| 鍵名 | 型別 | 必填或預設值 | 用途 |
| --- | --- | --- | --- |
| `database` | 字串 | 必填 | SQLite 檔案路徑，例如 `peekabell.db`。相對路徑從程式工作目錄起算。請指定檔案，避免使用目錄、URI、`?`、`#` 或 `:memory:` |
| `timezone` | 字串 | 必填 | 排程、日期統計與時間顯示使用的時區，例如 `Asia/Taipei` |
| `schedule` | 字串 | `"@every 30m"` | 預設於成功完成後等 30 分鐘。也接受五欄 cron（分、時、日、月、星期），例如 `"0 9 * * *"` 每天 9 點。其他 `@every` 間隔不支援 |
| `scrape_on_startup` | 布林 | `false` | 開啟時每次服務啟動若已綁定聊天室就嘗試立即搜尋，仍遵守冷卻與退避限制 |
| `notify_on_first_scan` | 布林 | `true` | 通知新資料庫首次完整搜尋時所有符合的物件。設為 `false` 時只記錄這些 ID，之後僅通知新符合的物件。重啟不重設首輪 |
| `verbose` | 布林 | `false` | 控制自動搜尋的進度回報。手動搜尋一律回報進度 |
| `telegram` | 物件 | 可省略 | 未綁定時可用 `/bind` 指定推播聊天室 |
| `search` | 物件清單 | 必填 | 至少一筆搜尋，每組條件合併後須有縣市 |
| `preferences` | 名稱對應偏好物件 | 空對照表 | 定義加分條件，供搜尋與篩選引用 |
| `filters` | 名稱對應條件物件 | 空對照表 | 定義可重用的篩選方案，供各筆搜尋引用 |

舊設定 `initial_scan: notify` 對應 `notify_on_first_scan: true`，`initial_scan: baseline` 對應 `notify_on_first_scan: false`。仍可讀取舊設定，新舊鍵不可同時使用。

啟動時自動檢查設定，也可執行 `peekabell check`。此指令只驗證 YAML 與搜尋條件，不需要 Telegram 憑證，也不會連線或修改資料庫。

可用 `./peekabell plan` 或 `docker compose run --rm peekabell plan` 離線預覽。每組查詢列出搜尋端條件、第一頁參數和本機比對方案。例如關閉 `strict_search` 時，必備冰箱只在本機比對。開啟後，搜尋端也會收到 `option=icebox`。相同查詢共用清單，查詢組數不含後續翻頁和詳情請求。

## Telegram Bot (telegram)

| 鍵名 | 型別 | 預設值 | 用途 |
| --- | --- | --- | --- |
| `telegram.format` | 字串 | `default` | 可選 `default`（一般）、`compact`（精簡）、`full`（完整） |
| `telegram.chat_id` | 整數 | `0`（未綁定） | 接收通知的聊天室 ID，可為負數。建議省略並透過 `/bind` 寫入 |

管理者 ID 優先從 `TELEGRAM_ALLOWED_USER_ID_FILE` 指定的檔案讀取，建議每行一個 ID。未指定檔案時讀取 `TELEGRAM_ALLOWED_USER_ID`，可用逗號分隔多個 ID。

## 搜尋與篩選 (search、filters)

`search` 與 `filters` 可用相同的條件欄位，`search` 填共同條件，個別方案放在 `filters`。

### 搜尋專用欄位

| 鍵名 | 型別 | 預設值 | 用途 |
| --- | --- | --- | --- |
| `search[].name` | 單行字串 | 空字串 | 在通知中標示搜尋來源 |
| `search[].merge_search` | 布林 | `false` | 同一搜尋內合併重疊的查詢範圍，保留各方案的離線條件 |
| `search[].strict_search` | 布林 | `false` | 將更多條件交給搜尋端預先篩選 |
| `search[].filters` | 名稱清單或物件 | 空清單 | 引用頂層 `filters` 已定義的方案，省略時只檢查共同條件 |
| `search[].filters.all_of` | 字串清單 | 空清單 | 所列方案都要通過 |
| `search[].filters.any_of` | 字串清單 | 空清單 | 有列出方案時至少通過一組 |

每筆 `search` 可加上選填的單行 `name`，例如 `name: 合租`。名稱只用於標示搜尋來源，不會送到 Nest，也不改變查詢條件。若同時符合「好多室友」和「室友一起」，通知標題為「找到 合租 符合篩選 好多室友、室友一起 的結果」。省略名稱時維持原本格式。同名搜尋合併顯示，建議使用不同名稱以便區分。

啟用 `merge_search: true` 時，同一筆搜尋內，位置、類型、關鍵字和其他送出參數須完全一致，且月租、坪數和樓層都要有交集。這三項採最寬範圍，房數及衛浴取選項聯集，未指定代表不限。每個方案仍獨立比對原始條件。放寬搜尋可能增加翻頁，也可能因資料未知而多出符合物件。用 `peekabell plan` 比較開關前後的清單查詢組數。關閉時仍共用完全相同的查詢。

每筆搜尋可設定 `strict_search: true`，預設為 `false`。開啟後，共同條件和各篩選方案中有搜尋代號的必備設備、必備特色、租金包含項目、允許的建築型態、須知及裝潢會一併送到 Nest。寫在 `search` 項目內，與 `region` 同層。設備名稱可用「冷氣」或「有冷氣」。衣櫃等沒有代號的設備與排除設備只在本機比對。

開啟後可能減少詳情請求，也可能因方案不同而增加清單查詢。Nest 若先排除資料不完整的物件，本機無法補回。對已取得的物件仍沿用原有的未知條件規則。

每筆 `search` 可用下列寫法引用過濾。

| 語法 | 解釋 |
| --- | --- |
| `filters: [A, B]` | A 或 B，等同 `filters: {any_of: [A, B]}` |
| `filters: {all_of: [A, B]}` | A 和 B |
| `filters: {all_of: [C], any_of: [A, B]}` | C 和 A、B 中至少一組（須另定義 C） |

共同條件與每個方案取交集。數值範圍包含上下限。檢查設定時拒絕可確定無解的組合，例如共同縣市為新北市，唯一引用的方案卻限定台北市。

### 範例

以下範例會搜尋新北市三房，租金 23,000 ~ 27,000 之間，包含冰箱和冷氣、洗衣機其中之一的物件。若改用 `all_of`，月租須在 24,000～25,000 元之間，且冰箱、冷氣、洗衣機都要有。

```yaml
search:
  - name: 新北三房
    region: 新北市
    rooms: {min: 3, max: 3}
    features:
      required: [有電梯, 免服務費, 非社會住宅]
    filters: [A, B]

filters:
  A:
    price: {min: 23000, max: 25000}
    facilities:
      required: [冰箱, 冷氣]

  B:
    price: {min: 24000, max: 27000}
    facilities:
      required: [冰箱, 洗衣機]
```

## 加分條件 (preferences)

`search[].preferences` 和 `filters.<名稱>.preferences` 都是選填的名稱清單，預設為空。名稱必須指向頂層 `preferences` 中的非空單行名稱。只支援引用，不接受行內物件、`any_of` 或 `all_of`。每組至少一項，群組內每個項目獨立加分。

```yaml
database: test.db
timezone: Asia/Taipei
search:
  - name: 新店
    region: 新北市
    filters: [合租]
    preferences: [生活便利]
filters:
  合租:
    price: {max: 43000}
    preferences: [空間]
preferences:
  生活便利:
    features: [有陽台]
    facilities:
      include: [天然瓦斯]
      exclude: [電視]
  空間:
    ping: {min: 30}
    bathrooms: {min: 2}
```

| 群組內欄位 | 格式與限制 |
| --- | --- |
| `facilities`、`features`、`tags` | 清單或偏好物件。設備可省略「有」，特色使用內建選項，標籤比對完整文字。 |
| `poster`、`building_type`、`rent_includes` | 清單或偏好物件，使用對應的內建選項。 |
| `price`、`ping`、`floor`、`rooms`、`bathrooms` | 非負整數範圍，使用 `min` 或 `max`，包含端點。 |

上述六種清單欄位可改用含 `include` 或 `exclude` 的物件，兩者可並用，至少填一個選項。直接寫清單等同 `include`。每個選項獨立判斷，`include` 在確認符合時加分，`exclude` 在確認不符合時加分。例如明列未提供電視才顯示「無電視」，未提及電視不加分。同組同欄位的兩份清單不得包含相同選項。

偏好不改變搜尋參數。只有通過篩選的方案會貢獻亮點。未知不加分，重複項目只顯示一次。請用 `plan` 預覽實際套用與略過的項目。

啟動時讀取設定、驗證引用並編譯搜尋方案。編輯檔案後請重啟。Telegram 查看條件與搜尋使用記憶體中的設定，修改排程等可寫欄位時會檢查檔案是否變更，再寫回設定。

## 比對方式

程式分為「完全」和「格式」比對：

- 完全比對：網頁上選項的完整文字
- 格式比對：通常非網頁上的選項，由程式撈取時判斷，依固定欄位、前綴或單位取值

### 條件型別、預設值與限制

以下鍵名以 `search[]` 或 `filters.<方案名稱>` 為起點。除 `region` 外都可省略。未指定的字串、清單和範圍不限制結果。

| 鍵名 | 型別 | 必填或預設值 |
| --- | --- | --- |
| `region` | 字串 | 每組搜尋與方案合併後必填，名稱見[位置選項表](locations.md) |
| `keywords`、`location.school`、`location.business` | 字串 | 空字串 |
| `location.sections` | 字串清單 | 空清單，超過五區時分批查詢 |
| `location.mrt.line` | 字串 | 使用捷運時必填 |
| `location.mrt.code` | 字串清單 | 空清單表示整條路線，填站名 |
| `location.mrt.distance` | 整數（公尺） | 選定路線後預設 `1000`，可選 `500`、`1000`、`1500`、`2000` |
| `price`、`ping`、`floor`、`rooms`、`bathrooms` | 範圍物件 | `min`、`max` 皆為選填非負整數，包含端點，省略一端表示該端不限 |
| `kinds`、`exclude`、`notice`、`fitment`、`rent_includes`、`excluded_keywords` | 字串清單 | 空清單，`kinds` 最多一項 |
| `features`、`facilities`、`tags` | 物件 | `required` 和 `exclude` 各為選填字串清單，預設皆空 |
| `building_type`、`poster` | 物件 | `include` 和 `exclude` 各為選填字串清單，預設皆空 |
| `require_address` | 布林 | `false` |
| `rental_notes.water`、`rental_notes.electricity`、`rental_notes.tenant` | 字串 | 空字串 |
| `rental_notes.minimum_lease_months` | 非負整數 | `0` 表示不限 |

每組方案的 `location` 須集中填在同一處。縣市、行政區、學校、商圈、捷運路線與站名請查閱[位置選項表](locations.md)。

### 內建選項

| 欄位 | 可選值 |
| --- | --- |
| `kinds` | `整層住家`、`獨立套房`、`分租套房`、`雅房`、`車位`、`其他` |
| `features.required` | `可養寵物`、`有電梯`、`可開伙`、`有汽車位`、`有機車位`、`有陽台`、`垃圾代收`、`近捷運`、`屋主直租`、`可短期租賃`、`降價物件`、`新上架`、`優選好屋`、`影片賞屋`、`AI影音講房`、`免服務費`、`免押金`、`押一付一`、`租金補貼`、`社會住宅`、`非社會住宅`、`可報稅`、`可入籍`、`高齡友善`、`有戶外窗` |
| `rent_includes` | `管理費`、`水費`、`電費`、`網路費`、`第四台`、`瓦斯費`、`清潔費`、`車位租金` |
| `building_type` | `公寓`、`電梯大樓`、`透天厝`、`別墅`、`農舍` |
| `exclude` | `排除一樓`、`排除頂樓`、`排除頂樓加蓋` |
| `notice` | `男女皆可`、`限男生`、`限女生` |
| `fitment` | `新裝潢`、`中檔裝潢`、`高檔裝潢` |
| `poster` | 屋主、代理人、仲介 |
| `facilities` | 嚴格搜尋支援`有冷氣`、`有熱水器`、`有冰箱`、`有洗衣機`、`有電視`、`有天然瓦斯`、`有網路`、`有第四台`、`有床`。可省略開頭的「有」，其他設備名稱只在本機比對 |

`features.exclude`、`tags`、`excluded_keywords` 和租住說明文字可自行填寫。標籤與排除特色依完整標籤文字比對，排除關鍵字則採部分比對。

- 整層住家及其他類型不能指定 `notice`。只有「其他」能將農舍列入 `building_type.include`。
- 獨立套房、分租套房及雅房不能指定房數或衛浴數。只有這三類可要求「有戶外窗」。
- 車位可指定租金、坪數與租金包含項目。請省略房數、衛浴、樓層、須知、裝潢、必備特色、允許型態、樓層排除與必備設備。

### 基本欄位

請使用 Nest 搜尋頁上的中文選項名稱。位置可依行政區、捷運、學校或商圈擇一設定。可用條件會隨物件類型改變。

| 網頁欄位 | 設定鍵名 | 填寫範例 | 比對方式 |
| --- | --- | --- | --- |
| 關鍵字 | `keywords` | `勤美` | nest 關鍵字搜尋 |
| 縣市 | `region` | `新北市` | 完全比對 |
| 位置/按鄉鎮 | `location.sections` | `[板橋區, 新莊區]` | 完全比對 |
| 位置/按捷運 | `location.mrt` | `{line: 板南線, code: [府中, 板橋]}` | 完全比對 |
| 位置/按學校 | `location.school` | `輔仁大學` | 完全比對 |
| 位置/按商圈 | `location.business` | `板橋後站商圈` | 完全比對 |
| 距站點 | `location.mrt.distance` | `1000` | 單選，限按捷運搜尋 |
| 類型 | `kinds` | `[整層住家]` | 完全比對，單選 |
| 租金（元／月） | `price` | `{min: 23000, max: 25000}` | 數值範圍 |
| 格局（房） | `rooms` | 3 房填 `{min: 3, max: 3}`，4 房以上填 `{min: 4}` | 數值範圍（房數） |
| 特色 | `features.required` | `[有電梯, 可開伙, 可養寵物, 免服務費, 非社會住宅]` | 完全比對，須全部符合 |
| 排除特色 | `features.exclude` | `[社會住宅]` | 物件標籤明確命中任一項才排除 |
| 租金含 | `rent_includes` | `[管理費, 水費]` | 完全比對，須全部包含 |
| 坪數 | `ping` | `{min: 20}` | 數值範圍 |
| 衛浴（衛） | `bathrooms` | `{min: 2}` | 數值範圍 |
| 設備 | `facilities` | `{required: [冰箱, 冷氣], exclude: [電視]}` | 格式比對，「有冰箱」可填「冰箱」 |
| 型態 | `building_type` | `{include: [電梯大樓, 公寓]}` | 完全比對 |
| 樓層 | `floor` | `{min: 2, max: 10}` | 數值範圍 |
| 排除 | `exclude` | `[排除一樓, 排除頂樓, 排除頂樓加蓋]` | 完全比對，命中任一項即排除 |
| 須知 | `notice` | `[男女皆可]` | 完全比對 |
| 裝潢 | `fitment` | `[新裝潢, 高檔裝潢]` | 完全比對 |

「特色」和「快捷篩選」都填在 `features.required`。要求「非社會住宅」時，明確標示「社會住宅」才會被本機排除。

### 物件清單與詳情頁

| 網頁欄位 | 設定鍵名 | 填寫範例 | 比對方式 |
| --- | --- | --- | --- |
| 標題下方的標籤 | `tags` | `{required: [近捷運]}` | 完全比對單一標籤 |
| 刊登者 | `poster` | `{include: [屋主, 代理人], exclude: [仲介]}` | 格式比對身分前綴，如「仲介吳先生」「仲介: 林小姐」 |
| 地址 | `require_address` | `true` | 檢查公開地址，排除「未揭露」等占位文字 |
| 租住說明 → 水費、電費 | `rental_notes.water`、`rental_notes.electricity` | `臺水`、`臺電` | 格式比對，接受「台／臺」及「繳費」「計費」後綴 |
| 租住說明 → 最短租期（月） | `rental_notes.minimum_lease_months` | `12` | 格式比對，將「一年」等文字換算成月。設定值是願意承諾的租期上限，填 12 時半年與一年都符合，兩年不符合 |
| 租住說明 → 身份要求 | `rental_notes.tenant` | `上班族` | 暫按完整文字比對，選項格式待確認 |
| 排除關鍵字 | `excluded_keywords` | `[短租, 分租]` | 部分比對，包含任一詞即排除 |

設備、特色和標籤用 `required` 指定全部必備、`exclude` 指定任一出現即排除。型態和刊登者用 `include` 指定任一可接受的選項、`exclude` 指定排除的選項。兩者可單獨使用，排除優先。

### 未知條件

清單無法判斷時先查詳情。比對每個方案時，只有確定不符合必備條件或確定命中排除項目才淘汰。查完仍未知的條件不阻擋通知。再依 `all_of`、`any_of` 組合結果。

| 情境 | 其他條件均符合時的結果 |
| --- | --- |
| 要求冰箱，詳情明列未提供冰箱 | 淘汰 |
| 要求冰箱，沒有設備資料 | 通知 |
| 排除電視，電視列在未提供設備 | 通知 |
| 排除電視，明列提供電視 | 淘汰 |
| 要求非社會住宅，無法確認 | 通知，不從描述推測 |
| 詳情重試後仍失敗，清單無法排除 | 以清單資料通知，未知欄位不宣稱已確認 |

`excluded_keywords` 比對清單及詳情的標題、標籤、類型、格局、坪數、樓層、社區、位置、交通、刊登者、更新與瀏覽文字、租金、描述、地址、房屋詳情、租住說明與設備文字。各欄位分開比對，不搜尋網址及內部代號。
