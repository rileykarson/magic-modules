clone:
ifndef OWNER_REPO
	$(error OWNER_REPO is undefined)
endif
	rm -rf ./old ./new
ifdef DEPTH
	git clone --depth=$(DEPTH) https://github.com/$(OWNER_REPO).git old
else
	git clone https://github.com/$(OWNER_REPO).git old
endif
	cp -r old/ new/

clean:
	cd old/; \
	    rm -rf google/ google-beta; \
		git checkout -- .; \
		git clean -f .
	cd new/; \
	    rm -rf google/ google-beta; \
		git checkout -- .; \
		git clean -f .
	rm -rf bin/

copy-provider:
ifndef OLD_REF
	$(error OLD_REF is undefined)
endif
ifndef NEW_REF
	$(error NEW_REF is undefined)
endif
	$(MAKE) clean
	cd old/; \
		git checkout $(OLD_REF); \
		real_package_name=github.com/hashicorp/terraform-provider-google; \
		real_folder_name=google; \
		fake_package_name=google/provider/old; \
		if [ -d "google-beta" ]; then \
			mv google-beta google; \
			real_package_name=github.com/hashicorp/terraform-provider-google-beta; \
			real_folder_name=google-beta; \
		fi; \
		find . -type f -name "*.go" -exec sed -i.bak "s~$$real_package_name/$$real_folder_name~$$fake_package_name/google~g" {} +; \
		sed -i.bak "s|$$real_package_name|$$fake_package_name|g" go.mod
	cd new/; \
		git checkout $(NEW_REF); \
		real_package_name=github.com/hashicorp/terraform-provider-google; \
		real_folder_name=google; \
		fake_package_name=google/provider/new; \
		if [ -d "google-beta" ]; then \
			mv google-beta google; \
			real_package_name=github.com/hashicorp/terraform-provider-google-beta; \
			real_folder_name=google-beta; \
		fi; \
		find . -type f -name "*.go" -exec sed -i.bak "s~$$real_package_name/$$real_folder_name~$$fake_package_name/google~g" {} +; \
		sed -i.bak "s|$$real_package_name|$$fake_package_name|g" go.mod
	go mod tidy

build:
	$(MAKE) copy-provider
	mkdir -p bin/
	go build -o ./bin/ .

copy-ga-beta:
ifndef GA_PATH
	$(error GA_PATH is undefined)
endif
ifndef BETA_PATH
	$(error BETA_PATH is undefined)
endif
	rm -rf ./old ./new ./bin
	cp -R "$(GA_PATH)" ./old
	cp -R "$(BETA_PATH)" ./new
	cd old/; \
		rm -rf .git; \
		real_package_name=github.com/hashicorp/terraform-provider-google; \
		real_folder_name=google; \
		fake_package_name=google/provider/old; \
		find . -type f -name "*.go" -exec sed -i.bak -e "s~$$real_package_name/$$real_folder_name~$$fake_package_name/google~g" -e "s~$$real_package_name/version~$$fake_package_name/version~g" {} +; \
		sed -i.bak "s|$$real_package_name|$$fake_package_name|g" go.mod; \
		find . -type f -name "*.bak" -delete
	cd new/; \
		rm -rf .git; \
		real_package_name=github.com/hashicorp/terraform-provider-google; \
		real_folder_name=google; \
		fake_package_name=google/provider/new; \
		if [ -d "google-beta" ]; then \
			mv google-beta google; \
			real_package_name=github.com/hashicorp/terraform-provider-google-beta; \
			real_folder_name=google-beta; \
		fi; \
		find . -type f -name "*.go" -exec sed -i.bak -e "s~$$real_package_name/$$real_folder_name~$$fake_package_name/google~g" -e "s~$$real_package_name/version~$$fake_package_name/version~g" {} +; \
		sed -i.bak "s|$$real_package_name|$$fake_package_name|g" go.mod; \
		find . -type f -name "*.bak" -delete
	go mod tidy

build-ga-beta:
	$(MAKE) copy-ga-beta
	mkdir -p bin/
	go build -o ./bin/ .

.PHONY: clone clean copy-provider build copy-ga-beta build-ga-beta
