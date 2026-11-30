"""Handler layer - REST endpoints."""

from news_creator.handler.expand_query_handler import create_expand_query_router
from news_creator.handler.generate_handler import create_generate_router
from news_creator.handler.health_handler import create_health_router
from news_creator.handler.recap_card_handler import create_recap_card_router
from news_creator.handler.recap_summary_handler import create_recap_summary_router
from news_creator.handler.summarize_handler import create_summarize_router
from news_creator.handler.theme_page_handler import create_theme_page_router
from news_creator.handler.translate_handler import create_translate_router

__all__ = [
    "create_expand_query_router",
    "create_generate_router",
    "create_health_router",
    "create_recap_card_router",
    "create_recap_summary_router",
    "create_summarize_router",
    "create_theme_page_router",
    "create_translate_router",
]
