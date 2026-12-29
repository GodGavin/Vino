package parser

import (
	"strconv"
	"strings"
)

// 中文数字/大写数字 -> 值
var CnNum = map[rune]int{
	'〇': 0, '一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	'零': 0,
	'壹': 1, '贰': 2, '叁': 3, '肆': 4, '伍': 5, '陆': 6, '柒': 7, '捌': 8, '玖': 9,
	'貮': 2, '两': 2,
}

var CnUnit = map[rune]int{
	'十': 10, '拾': 10,
	'百': 100, '佰': 100,
	'千': 1000, '仟': 1000,
	'万': 10000, '萬': 10000,
	'亿': 100000000, '億': 100000000,
	'兆': 1000000000000,
}

// numElt 复刻 Python 里 int(数字) 与 str(普通字符) 两种元素。
type numElt struct {
	isNum bool  // 是否为数字（含单位乘算后的值）
	val   int   // isNum 时有效
	r     rune  // 非数字字符
}

// ParseCnNumber 将中文数字串转为阿拉伯数字串，等价于 local_parser.parse_cn_number。
// 例：三百八十二 => 382；一万一千一百零一 => 11101；三月十五号 => 3月15号。
func ParseCnNumber(cnSentence string) string {
	// 第一遍：数字与单位就地合并（乘法），单位之前不是数字则根据是否为十决定。
	words1 := []numElt{{}} // 哨兵，对应 Python 的 [None]
	for _, w := range cnSentence {
		if unit, ok := CnUnit[w]; ok {
			last := &words1[len(words1)-1]
			if last.isNum {
				last.val *= unit
			} else if unit == 10 {
				words1 = append(words1, numElt{isNum: true, val: 10})
			} else {
				words1 = append(words1, numElt{r: w})
			}
		} else if d, ok := CnNum[w]; ok {
			words1 = append(words1, numElt{isNum: true, val: d})
		} else {
			words1 = append(words1, numElt{r: w})
		}
	}

	// 第二遍：相邻数字相加合并（只有两边都是数字才合并，否则并列）。
	words2 := []numElt{{}}
	for _, it := range words1[1:] {
		last := &words2[len(words2)-1]
		if it.isNum && last.isNum {
			last.val += it.val
		} else {
			words2 = append(words2, it)
		}
	}

	var b strings.Builder
	for _, it := range words2[1:] {
		if it.isNum {
			b.WriteString(strconv.Itoa(it.val))
		} else {
			b.WriteRune(it.r)
		}
	}
	return b.String()
}
