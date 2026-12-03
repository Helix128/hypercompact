package cliargs

import "strings"

// SplitPositionalAndFlags lets callers pass positional args before or after flags.
func SplitPositionalAndFlags(args []string, valueFlags map[string]bool) (pos []string, flags []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && valueFlags[arg] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, arg)
	}
	return pos, flags
}
