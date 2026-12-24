package udb_plugin_temporal

func udbRenderValue[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
