package orxtr

import "strings"

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type optionalBoolFlag struct {
	set   bool
	value bool
}

func (o *optionalBoolFlag) String() string {
	if !o.set {
		return ""
	}
	if o.value {
		return "true"
	}
	return "false"
}

func (o *optionalBoolFlag) Set(value string) error {
	o.set = true
	switch value {
	case "", "true", "1":
		o.value = true
	default:
		o.value = false
	}
	return nil
}

func (o *optionalBoolFlag) IsBoolFlag() bool { return true }
func (o *optionalBoolFlag) ptr() *bool {
	if !o.set {
		return nil
	}
	value := o.value
	return &value
}
