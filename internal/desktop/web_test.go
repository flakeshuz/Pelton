package desktop

import "testing"

func TestWebPortFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{name: "default", want: 8080},
		{name: "configured", value: "8086", want: 8086},
		{name: "zero", value: "0", wantErr: true},
		{name: "too large", value: "65536", wantErr: true},
		{name: "not a port", value: "web", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("PELTON_WEB_PORT", test.value)
			got, err := webPortFromEnv()
			if (err != nil) != test.wantErr {
				t.Fatalf("webPortFromEnv() error = %v, wantErr %t", err, test.wantErr)
			}
			if err == nil && got != test.want {
				t.Fatalf("webPortFromEnv() = %d, want %d", got, test.want)
			}
		})
	}
}
