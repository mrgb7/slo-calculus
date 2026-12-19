"""Fit daily error ratios and return predictive draws of the next month's mean."""
import json
import sys

import numpy as np
import pandas as pd
from prophet import Prophet


def forecast(start, errors):
    history = pd.DataFrame({
        "ds": pd.date_range(start=start, periods=len(errors), freq="D"),
        "y": errors,
    })
    model = Prophet(
        weekly_seasonality=True,
        daily_seasonality=False,
        yearly_seasonality=False,
        uncertainty_samples=2000,
    )
    model.fit(history, seed=42)
    future = model.make_future_dataframe(periods=30, include_history=False)
    np.random.seed(42)
    # Each column is one trajectory. Average within paths before taking quantiles.
    paths = model.predictive_samples(future)["yhat"]
    return np.clip(paths, 0, 1).mean(axis=0).tolist()


if __name__ == "__main__":
    json.dump(forecast(**json.load(sys.stdin)), sys.stdout, allow_nan=False)
