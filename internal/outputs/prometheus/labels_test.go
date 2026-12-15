package prometheus

import "testing"

func TestScrapeLabelRendering(t *testing.T) {
	var encoder scrapeLabelEncoder
	const base = `{"a":"first","dim_z":"fallback","x":"last"}`
	for _, tc := range []struct{ base, dims, want string }{
		{base, `{"z":"override","a_b":"x\n\u0022\\"}`, `{a="first",dim_a_5fb="x\n\"\\",dim_z="override",x="last"}`},
		{base, `{}`, `{a="first",dim_z="fallback",x="last"}`},
		{`{"y":"next"}`, `{"z":"2"}`, `{dim_z="2",y="next"}`},
		{`null`, `null`, `{}`},
	} {
		got, err := encoder.fields(tc.base, tc.dims)
		if err != nil || got != tc.want {
			t.Fatalf("got %q, want %q, err %v", got, tc.want, err)
		}
	}
	for _, input := range [][2]string{{"bad", "{}"}, {"{}", "bad"}} {
		if _, err := encoder.fields(input[0], input[1]); err == nil {
			t.Fatal("malformed label JSON accepted")
		}
	}
}
