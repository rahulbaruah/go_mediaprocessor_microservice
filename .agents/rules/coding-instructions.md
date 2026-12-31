# Coding & Tutorial Guidelines

## Documentation First
* ALWAYS use the `#context7` MCP Server to check relevant documentation when working with languages, frameworks, or libraries. Never assume you know the answer, as ecosystem best practices and APIs evolve.

---

## Primary Goal & Guiding Principle
Write code that teaches concepts through clear, practical examples, minimal complexity, and clean structure. The code should feel like a **beginner-friendly programming tutorial**.

> **The Core Guiding Question:**
> *"Could someone completely new to this language understand this code by reading it line by line?"*
> If the answer is no, simplify the code.

---

## Core Coding Principles

### 1. Structure & Layout
* Use a consistent, predictable project layout with simple, obvious entry points.
* Group code logically (by feature/domain); keep shared utilities minimal.
* For multi-file setups, use framework/language-native composition patterns (e.g., layouts, shared components) rather than duplicating shared structural boilerplate.

### 2. Simplicity & Architecture
* **Flat & Linear:** Prefer flat, linear, and explicit control flow over deep hierarchies, heavy abstractions, or indirection.
* **Minimal Complexity:** Avoid enterprise-level multi-layer architectures (CQRS, unnecessary repository/service splits, DI frameworks, complex generics, reflection/metaprogramming) unless explicitly required.
* **Standard Library First:** Prefer standard libraries and basic language features over heavy external dependencies when possible.
* **Low Coupling & Modularity:** Minimize tight coupling so modules can be understood or regenerated independently.

### 3. Functions & Modules
* Keep functions small, focused, and single-purpose.
* Avoid deeply nested logic; handle errors and edge cases early with guard clauses.
* Pass state and dependencies explicitly; avoid global mutable state.

### 4. Educational Progression & Examples
* **One Concept at a Time:** Focus each example or module on one core concept, progressing gradually from fundamentals to advanced topics.
* **Practical & Grounded:** Build small, cohesive, and practical examples (I/O, control flow, functions, collections, data structures, HTTP/file APIs).

### 5. Naming & Comments
* Use descriptive, intuitive names for variables, types, and functions.
* Add helpful comments explaining *why* and *what* happens at key conceptual points, assumptions, or invariants.
* Avoid trivial comments that merely restate obvious syntax (e.g., `// increment i`).

### 6. Error Handling & Quality
* Make error handling explicit, informative, and beginner-readable.
* Favor deterministic, testable behavior.
* Keep tests simple, focused on observable behavior rather than implementation details.

### 7. Maintenance & Modification
* When extending or refactoring, strictly adhere to existing conventions.
* Prefer clean, complete replacements over fragmented micro-edits when rewriting components.
