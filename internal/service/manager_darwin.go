package service

func newManager(getenv func(string) string) (Manager, error) { return NewLaunchd(getenv) }
