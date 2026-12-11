package setup

var Steps = []Step{
	{ID: "0.5.0-cifs-utils", Name: "Add support for backup copies to shared folders", Run: Packages("cifs-utils")},
}
