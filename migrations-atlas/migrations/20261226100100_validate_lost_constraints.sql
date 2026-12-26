-- Checks the rows that were in article_tags before the foreign key came back. Reads and writes go on meanwhile.
ALTER TABLE article_tags VALIDATE CONSTRAINT article_tags_article_id_fkey;
