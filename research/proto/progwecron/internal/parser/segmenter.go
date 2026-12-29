package parser

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Token 词元，word 为词面，flag 为粗粒度词性（仅用于跳过 “动词+我”）。
type Token struct {
	Word string
	Flag string
}

// keepWords 直接按词匹配（替代 jieba 词典）。值即词性标签。
// 故意不收录 ignore_words 里的词（如 每天/每年/今天下午），以保证 consume_* 能逐词匹配。
var keepWords = map[string]string{}

// keepVerbs 用于 v+我 跳过逻辑。
var VerbFlags = map[string]struct{}{}

func init() {
	words := []string{
		// 词性 tag（posseg 约定）
		"去:v", "来:v", "叫:v", "提醒:v", "还:v", "打:v", "买:v", "开:v", "拿:v", "发:v", "写:v",
		"吃:v", "睡:v", "起床:v", "坐:v", "看:v", "上:v", "下:v", "放:v", "要:v", "请:v", "回:v",
		"通知:v", "告诉:v", "让:v", "送:v", "找:v", "复习:v", "交:v", "取:v", "弄:v", "查:v",
		// jieba 将这两个合成一个 v 词，作为整体才能让 v+我 跳过/peek 行为一致
		"吃饭:v", "睡觉:v",
		"星期:d", "下星期:d", "下个星期:d", "礼拜:d", "下礼拜:d", "下个礼拜:d",
		"上午:d", "中午:d", "下午:d", "傍晚:d", "晚上:d", "今晚:d",
	}
	for _, w := range words {
		idx := strings.LastIndexByte(w, ':')
		word, tag := w[:idx], w[idx+1:]
		keepWords[word] = tag
		if tag == "v" {
			VerbFlags[word] = struct{}{}
		}
	}
	// 时间/重复相关多字词，全部为名词性
	timeWords := []string{
		"早上", "早晨", "今早", "今天", "今晚", "明早", "明晚", "凌晨", "半夜", "夜里", "深夜",
		"明天", "明日", "明儿", "后天", "大后天", "下周", "下个月", "下月", "今年", "明年", "后年",
		"半小时", "半个", "钟头", "小时", "等会", "一会", "一会儿", "分钟", "秒钟",
		"农历", "阴历", "工作日", "小时候", "每个月", "每个月",
		"准时", "每隔", "间隔", "个", "号", "日", "点", "点钟", "点整", "時",
		// 名词性词：半导体制冷片 切成 半导体/制冷/片，避免露出单独的 半 被当成半点
	"半导体", "制冷",
	}
	for _, w := range timeWords {
		if _, ok := keepWords[w]; !ok {
			keepWords[w] = "n"
		}
	}
}

// maxWordLen 供前缀匹配使用。
var maxWordLen = 4

// Tokenize 简易分词：复刻 jieba HMM=False 的关键行为——
// 纯数字段/ASCII 段各成一词；中文按词典最长前缀匹配；未收录汉字逐字成词。
func Tokenize(input string) []Token {
	input = normalizeInput(input)
	var toks []Token
	runes := []rune(input)
	i := 0
	n := len(runes)
	for i < n {
		r := runes[i]
		switch {
		case unicode.IsSpace(r):
			var b strings.Builder
			for i < n && unicode.IsSpace(runes[i]) {
				b.WriteRune(runes[i])
				i++
			}
			toks = append(toks, Token{Word: b.String(), Flag: "x"})
		case isDigit(r):
			j := i
			for j < n && isDigit(runes[j]) {
				j++
			}
			toks = append(toks, Token{Word: string(runes[i:j]), Flag: "m"})
			i = j
		case unicode.IsLetter(r) && r < 0x4E00:
			// ASCII 字母段
			j := i
			for j < n && unicode.IsLetter(runes[j]) && runes[j] < 0x4E00 {
				j++
			}
			toks = append(toks, Token{Word: string(runes[i:j]), Flag: "eng"})
			i = j
		case r >= 0x4E00 && r <= 0x9FFF:
			head := reduceWord(keepWords, runes, i, n)
			if head != "" {
				toks = append(toks, Token{Word: head, Flag: keepWords[head]})
				i += utf8.RuneCountInString(head)
				continue
			}
			toks = append(toks, Token{Word: string(r), Flag: "n"})
			i++
		default:
			// 标点等单独成词
			toks = append(toks, Token{Word: string(r), Flag: "x"})
			i++
		}
	}
	return toks
}

// reduceWord 在 runes[i:] 上按词典最长前缀贪心匹配。
func reduceWord(dict map[string]string, runes []rune, i, n int) string {
	limit := maxWordLen
	if n-i < limit {
		limit = n - i
	}
	for l := limit; l >= 1; l-- {
		w := string(runes[i : i+l])
		if _, ok := dict[w]; ok {
			return w
		}
	}
	return ""
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// normalizeInput 复刻 local_parser 的 ad-hoc 补丁：
// re.sub(r'([周|星期]\w)(\d)', r'\1 \2', text) —— 在 周X/星期X 与紧跟数字之间插空格。
func normalizeInput(text string) string {
	text, _ = splitWeekdayDigit(text)
	return text
}

func splitWeekdayDigit(text string) (string, bool) {
	rs := []rune(text)
	var b strings.Builder
	i := 0
	for i < len(rs) {
		// 复刻 re.sub(r'([周|星期]\w)(\d)', r'\1 \2', text)
		if (rs[i] == '周' || rs[i] == '星' || rs[i] == '期') &&
			i+2 < len(rs) && isWordChar(rs[i+1]) && isDigit(rs[i+2]) {
			b.WriteRune(rs[i])
			b.WriteRune(rs[i+1])
			b.WriteRune(' ')
			i += 2
			continue
		}
		b.WriteRune(rs[i])
		i++
	}
	return b.String(), false
}

// isWordChar 等价于 Python 的 \w（含 CJK）。
func isWordChar(r rune) bool {
	return isDigit(r) || r == '_' || unicode.IsLetter(r)
}
