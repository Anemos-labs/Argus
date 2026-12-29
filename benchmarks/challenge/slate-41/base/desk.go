package plan

func Inventory(batch Request) int { return len(batch.Packets) }
