def quiet(local_slot, calendar):
    for weekday in calendar["days"]:
        origin = 48 * weekday + calendar["start"]
        if (local_slot - origin) % 336 < calendar["duration"]:
            return True
    return False
