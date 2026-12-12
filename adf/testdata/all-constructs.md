# All constructs

Paragraph with **strong**, *emphasis*, ***both***, ~~strike~~, `code`, **`code inside strong`**, a [link](https://example.com/docs?q=1 "title"), and a bare https://example.com/auto link.\
This line follows a hard break.

## Second heading

- Bullet item
- Nested parent
  - Nested child

3. Ordered from three
4. Ordered next

- [x] Done task with **bold**
- [ ] Open task

  Second paragraph of the open task.

- [ ] Task with a nested bullet
  - Plain nested bullet

- [ ] Task with a nested task
  - [x] Nested done task

> Quote paragraph one.
>
> Quote paragraph two.

---

    indented code
    keeps a dollar $5

```go
fmt.Println("fenced")
```

```latex
E = mc^2
```

Inline math $a+b$ then display math.

$$
\frac{1}{2}
$$

```mermaid
flowchart TD
  A-->B
```

![diagram](https://example.com/pic.png)

Words before ![badge](https://example.com/badge.svg) words after.

| Header A | Header B |
| --- | --- |
| **cell** | [inside](https://example.com/cell) |
