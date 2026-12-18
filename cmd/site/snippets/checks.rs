use shanraq_core::{Currency, Money, MoneyError};

fn main() {
    let usd = Money::from_minor(Currency::Usd, 100);
    let kzt = Money::from_minor(Currency::Kzt, 100);

    assert_eq!(
        usd.checked_add(kzt),
        Err(MoneyError::CurrencyMismatch)
    );
}
