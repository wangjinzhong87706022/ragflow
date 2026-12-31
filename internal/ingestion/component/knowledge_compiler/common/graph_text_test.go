package common

import "testing"

func TestMaskPhoneNumbers(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"值班电话13812345678。", "值班电话138****5678。"},
		{"手机：+86 138-1234-5678", "手机：+86 138****5678"},
		{"传真0919-1234567，座机09195324567。", "传真0919-***4567，座机0919-***4567。"},
		{"库容786.8万立方米，编号123456789012345。", "库容786.8万立方米，编号123456789012345。"},
		{"已脱敏 138****5678、0919-***4567。", "已脱敏 138****5678、0919-***4567。"},
	}
	for _, c := range cases {
		if got := MaskPhoneNumbers(c.in); got != c.want {
			t.Fatalf("MaskPhoneNumbers(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSanitizeGraphDescriptionStripsNoise(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"·黄堡", "黄堡"},
		{"<table><tr><td>石柱</td><td>柳林水文站</td></tr></table>", "石柱 柳林水文站"},
		{"主汛期汛限水位&nbsp;786.8米", "主汛期汛限水位 786.8米"},
		{"OPERATIONMANUALFORTAOQVPORESERVOIR\n主汛期汛限水位786.8米", "主汛期汛限水位786.8米"},
		{"RESERVOIR OPERATION MANUAL\n库容786.8万立方米", "库容786.8万立方米"},
		{"陕水发〔2020〕15号\n陕西省桃曲坡水库灌溉中心文件\n关于水库调度的批复\n你单位《关于...》收悉。\n库容786.8万立方米。", "库容786.8万立方米。"},
		{"联系电话：13812345678\n值班电话：0919-1234567\n备注：\n库容786.8万立方米，值班电话13812345678。", "库容786.8万立方米，值班电话138****5678。"},
		{"<td></td><td> </td>", ""},
	}
	for _, c := range cases {
		if got := SanitizeGraphDescription(c.in); got != c.want {
			t.Fatalf("SanitizeGraphDescription(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
