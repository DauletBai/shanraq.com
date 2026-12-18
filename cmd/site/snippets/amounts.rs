use shanraq_core::Currency::Usd;
use shanraq_core::Money;

fn main() {
    let price = Money::from_minor(Usd, 1250);
    let fee = Money::from_minor(Usd, 25);
    let total = price.checked_add(fee);

    assert_eq!(total, Ok(Money::from_minor(Usd, 1275)));
}
