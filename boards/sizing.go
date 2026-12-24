package boards

import "github.com/benwiebe/udb-plugin-library/types"

func (*ClockDateBoard) Sizing() types.BoardSizing      { return types.BoardSizing{} }
func (*CountdownBoard) Sizing() types.BoardSizing      { return types.BoardSizing{} }
func (*DateBoard) Sizing() types.BoardSizing           { return types.BoardSizing{} }
func (*DigitalClockBoard) Sizing() types.BoardSizing   { return types.BoardSizing{} }
func (*UpcomingEventsBoard) Sizing() types.BoardSizing { return types.BoardSizing{} }
func (*WorldClockBoard) Sizing() types.BoardSizing     { return types.BoardSizing{} }
