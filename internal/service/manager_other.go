//go:build !windows && !darwin

package service

func newManager(getenv func(string) string) (Manager, error) {
	sd, err := NewSystemd(getenv)
	if err != nil {
		return nil, err
	}
	return sd, nil
}
