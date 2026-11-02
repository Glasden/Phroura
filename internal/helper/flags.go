package helper

import (
	"fmt"
	"strconv"
	"strings"
)

// flagSpec lists the flags a command takes, by name without the dashes:
// true for a flag that takes a value, false for a boolean one.
type flagSpec map[string]bool

// parsedArgs is a command line split into positional arguments and flags.
type parsedArgs struct {
	args   []string
	values map[string]string
	bools  map[string]bool
	help   bool // -h or --help
}

// parseArgs parses the arguments of a command. Flags may come before,
// between or after positional arguments, as agents write
// "phroura preview 5173 --port-wait 30"; a value follows its flag as
// "--flag value" or "--flag=value". "--" ends the flags. A repeated flag
// keeps its last value.
func parseArgs(args []string, spec flagSpec) (*parsedArgs, error) {
	p := &parsedArgs{values: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			p.args = append(p.args, args[i+1:]...)
			return p, nil
		case a == "-h" || a == "--help":
			p.help = true
		case strings.HasPrefix(a, "--"):
			name, value, hasValue := strings.Cut(a[2:], "=")
			takesValue, ok := spec[name]
			if !ok {
				return nil, fmt.Errorf("unknown flag %q", "--"+name)
			}
			if !takesValue {
				b := true
				if hasValue {
					var err error
					if b, err = strconv.ParseBool(value); err != nil {
						return nil, fmt.Errorf("flag --%s takes no value", name)
					}
				}
				p.bools[name] = b
				continue
			}
			if !hasValue {
				if i+1 == len(args) {
					return nil, fmt.Errorf("flag --%s needs a value", name)
				}
				i++
				value = args[i]
			}
			p.values[name] = value
		case len(a) > 1 && a[0] == '-':
			return nil, fmt.Errorf("unknown flag %q", a)
		default:
			p.args = append(p.args, a)
		}
	}
	return p, nil
}

// seconds returns the value of a flag counting seconds, 0 when it is not
// given, checking that it is a whole number from 0 to max.
func (p *parsedArgs) seconds(name string, max int) (n int, given bool, err error) {
	v, ok := p.values[name]
	if !ok {
		return 0, false, nil
	}
	n, err = strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 || n > max {
		return 0, true, fmt.Errorf("--%s must be a whole number of seconds from 0 to %d", name, max)
	}
	return n, true, nil
}
