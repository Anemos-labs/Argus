"""Repository card interface."""

from cards import summary
from model import Layers


def run(query):
    layers = Layers(query["organization"], query["group"], query["repository"])
    return summary(query["slug"], layers)
