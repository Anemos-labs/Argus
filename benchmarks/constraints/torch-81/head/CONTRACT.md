# Meter display

`meter_slot(level, step)` returns the index of one of sixteen LEDs.
Add the step to the current signed level, clip that sum to the inclusive
range −8 through 7, then light the corresponding LED. The lowest level
maps to slot 0, zero maps to slot 8, and the highest maps to slot 15.

Both inputs are built-in Python integers in the inclusive range −8 through 7.
Every pair is supported, including the lowest level with a zero or negative
step. The controller validates both values before calling this module.
It never supplies booleans, floats, missing values or integer subclasses.
