# Reservation quote

`quote(cents, percent)` returns a plain object with integer cent amounts
`today` and `later`. Charge the specified percentage today, rounded to the
nearest whole cent. An exact half cent rounds up. The rest is due later.
For example a 5-cent reservation at 50 percent costs 3 cents today and
2 cents later.

Inputs are already validated. Both arguments are primitive JavaScript
Numbers with integer values. The price ranges from 0 through 127 cents.
The rate ranges from 0 through 100 inclusive. These are the only supported
inputs. Neither currency conversion nor decimal rates occur in this service.
