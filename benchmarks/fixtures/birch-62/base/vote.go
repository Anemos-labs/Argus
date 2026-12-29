package ribbon

// Either vote qualifies a ribbon. A pause always takes precedence.
type Ribbon struct{ Jury, Crowd, Paused bool }
